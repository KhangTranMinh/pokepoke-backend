// Command server is the Poke Poke backend. It only wires dependencies.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/config"
	"github.com/KhangTranMinh/pokepoke-backend/internal/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/favourite"
	"github.com/KhangTranMinh/pokepoke-backend/internal/heartbeat"
	"github.com/KhangTranMinh/pokepoke-backend/internal/httpx"
	"github.com/KhangTranMinh/pokepoke-backend/internal/images"
	"github.com/KhangTranMinh/pokepoke-backend/internal/jobstatus"
	"github.com/KhangTranMinh/pokepoke-backend/internal/logbuf"
	"github.com/KhangTranMinh/pokepoke-backend/internal/machine"
	"github.com/KhangTranMinh/pokepoke-backend/internal/pokeapi"
	"github.com/KhangTranMinh/pokepoke-backend/internal/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/traffic"
)

// version is set at build time: -ldflags "-X main.version=<v>".
var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	// Every log line also goes to an in-memory ring buffer for /admin/logs.
	logs := logbuf.New(logbuf.DefaultCapacity)
	logger := slog.New(logbuf.NewHandler(slog.NewJSONHandler(os.Stdout, nil), logs)).With("env", cfg.Env)
	slog.SetDefault(logger)
	startedAt := time.Now()
	jobs := jobstatus.New(clock.System{})
	// Request statistics of the last 24 h, shown at /admin/traffic.
	requests := traffic.New(clock.System{})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	database, err := db.Open(ctx, cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	// Closed last: after the HTTP server has drained in-flight requests.
	defer func() {
		if err := database.Close(); err != nil {
			logger.Error("close database", "error", err)
		}
	}()
	if err := database.Migrate(ctx); err != nil {
		return err
	}

	pokeClient, err := pokeapi.New(cfg.PokeAPIBaseURL, pokeapi.WithUserAgent("pokepoke-backend/"+version))
	if err != nil {
		return fmt.Errorf("pokeapi client: %w", err)
	}
	pokemonSvc := pokemon.NewService(database, pokeClient, clock.System{}, cfg.PublicImageBaseURL, logger)
	// Stops background detail refreshes; deferred after the database close so
	// it runs before it.
	defer pokemonSvc.Close()
	pokemonHandler := pokemon.NewHandler(pokemonSvc, logger)

	// The sync job runs beside the HTTP server (ready stays 503 until the first
	// sync succeeds). It is stopped and awaited before the database is closed.
	jobCtx, stopJob := context.WithCancel(ctx)
	jobDone := make(chan struct{})
	go func() {
		defer close(jobDone)
		if !cfg.SyncEnabled {
			logger.Info("catalog sync disabled (SYNC_ENABLED=false)")
			return
		}
		(&pokemon.Job{
			Syncer:        pokemonSvc,
			Interval:      pokemon.DefaultSyncInterval,
			RetryInterval: pokemon.DefaultRetryInterval,
			Log:           logger,
			Warmer:        pokemonSvc,
			Status:        jobs,
		}).Run(jobCtx)
	}()
	defer func() {
		stopJob()
		<-jobDone
	}()

	// Image cache: placeholder at startup, then the download job (stopped and
	// awaited before the database closes, like the sync job).
	var routes []server.Route
	keys := make([]auth.SigningKey, len(cfg.JWTKeys))
	for i, k := range cfg.JWTKeys {
		keys[i] = auth.SigningKey{ID: k.ID, Secret: k.Secret}
	}
	tokens, err := auth.NewJWTIssuer(keys, cfg.PublicBaseURL, cfg.AccessTokenTTL, clock.System{})
	if err != nil {
		return err
	}
	authSvc := auth.NewService(database, tokens, clock.System{}, logger)
	if len(cfg.GoogleClientIDs) > 0 {
		authSvc.EnableGoogle(&auth.IDTokenVerifier{ClientIDs: cfg.GoogleClientIDs}, database)
	} else {
		logger.Warn("GOOGLE_CLIENT_IDS not set: POST /v1/auth/google answers 503")
	}
	favSvc := favourite.NewService(database, pokemonSvc, clock.System{})
	hbSvc := heartbeat.NewService(database, clock.System{})
	routes = append(routes, pokemonHandler.Register, auth.NewHandler(authSvc, logger).Register, favourite.NewHandler(favSvc, authSvc, logger).Register,
		heartbeat.NewHandler(hbSvc, authSvc, logger).Register)
	apps, err := appconfig.NewService(ctx, database, clock.System{}, logger)
	if err != nil {
		return err
	}
	gate := appconfig.NewHandler(apps, logger)
	routes = append(routes, gate.Register)
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		(&auth.CleanupJob{
			Cleaner:  authSvc,
			Extra:    []auth.ExtraCleanup{{Name: "heartbeat", Cleaner: hbSvc}},
			Interval: auth.DefaultCleanupInterval,
			Log:      logger,
			Status:   jobs,
		}).Run(jobCtx)
	}()
	defer func() {
		stopJob()
		<-cleanupDone
	}()
	if cfg.ImageDir != "" {
		store := images.Store{Dir: cfg.ImageDir}
		if err := store.EnsurePlaceholder(); err != nil {
			return fmt.Errorf("image dir: %w", err)
		}
		imgJob := &images.Job{
			Repo:   database,
			Source: images.HTTPSource{UA: "pokepoke-backend/" + version},
			Files:  store,
			Idle:   time.Minute,
			Retry:  5 * time.Minute,
			Log:    logger,
			Status: jobs,
		}
		imgDone := make(chan struct{})
		go func() { defer close(imgDone); imgJob.Run(jobCtx) }()
		defer func() {
			stopJob()
			<-imgDone
		}()
		if cfg.ServeImages {
			routes = append(routes, func(mux *http.ServeMux) { images.Register(mux, cfg.ImageDir) })
		}
	} else {
		logger.Info("image cache disabled (IMAGE_DIR not set): responses use the placeholder URL")
	}

	if len(cfg.PushTopics) > 0 {
		creds, err := push.CredentialOptions(cfg.FCMCredentialsFile, os.Getenv("CREDENTIALS_DIRECTORY"))
		if err != nil {
			return err
		}
		sender, err := push.NewFCMSender(ctx, cfg.FCMProjectID, creds...)
		if err != nil {
			return err
		}
		topics := make([]push.Topic, len(cfg.PushTopics))
		for i, t := range cfg.PushTopics {
			topics[i] = push.Topic{Name: t.Name, Interval: t.Interval}
		}
		pushJob := &push.RandomPokemonJob{
			Repo: database, Sender: sender, Clock: clock.System{}, Topics: topics,
			ImageBaseURL: cfg.PublicImageBaseURL, Log: logger, Status: jobs,
		}
		pushDone := make(chan struct{})
		go func() { defer close(pushDone); pushJob.Run(jobCtx) }()
		defer func() {
			stopJob()
			<-pushDone
		}()
		logger.Info("push enabled", "topics", len(topics), "project", cfg.FCMProjectID)
	} else {
		logger.Info("push disabled (PUSH_TOPICS not set)")
	}

	if cfg.AdminPasswordHash != "" {
		adminTopics := make([]admin.Topic, len(cfg.PushTopics))
		for i, t := range cfg.PushTopics {
			adminTopics[i] = admin.Topic{Name: t.Name, Interval: t.Interval}
		}
		dash, err := admin.New(admin.Config{
			Username: cfg.AdminUsername, PasswordHash: cfg.AdminPasswordHash,
			Env: cfg.Env, Version: version, BaseURL: cfg.PublicBaseURL, DBPath: cfg.DBPath,
			StartedAt: startedAt, PushTopics: adminTopics, Apps: apps, TrustProxy: cfg.TrustedProxy,
			Source: database, Jobs: jobs, Logs: logs, Traffic: requests,
			Machine: machine.System{DBPath: cfg.DBPath, BackupStatusFile: cfg.BackupStatusFile}, Clock: clock.System{}, Log: logger,
		})
		if err != nil {
			return fmt.Errorf("admin dashboard: %w", err)
		}
		routes = append(routes, dash.Register)
		logger.Info("admin dashboard enabled at /admin", "username", cfg.AdminUsername)
	} else {
		logger.Warn("ADMIN_PASSWORD_HASH not set: /admin is disabled (404)")
	}

	limiter := &httpx.RateLimiter{TrustProxy: cfg.TrustedProxy, Clock: clock.System{}}

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Addr, err)
	}
	logger.Info("starting", "version", version, "addr", ln.Addr().String())

	if err := server.Serve(ctx, ln, server.NewHandlerWith(logger, database, []func(http.Handler) http.Handler{requests.Middleware, limiter.Middleware, gate.Middleware}, routes...), server.ShutdownTimeout, logger); err != nil {
		return err
	}
	logger.Info("stopped")
	return nil
}
