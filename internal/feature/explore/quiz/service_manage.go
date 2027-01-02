package quiz

// Việc của người vận hành: tạo quiz, bật / tắt, xem tỉ lệ đúng. Trang /admin/operations/quizzes (B29) gọi các hàm này.
// Không có hàm sửa đáp án: quiz sai thì tắt và tạo quiz khác.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/images"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// WrongNames is how many wrong names a quiz offers next to the right one.
const WrongNames = 3

var (
	// ErrNoImages means the image cache is off (IMAGE_DIR not set).
	ErrNoImages = errors.New("quiz: image cache is off")
	// ErrUnknownPokemon means the answer is not in the catalog.
	ErrUnknownPokemon = errors.New("quiz: unknown pokemon")
	// ErrNoArtwork means the artwork of the answer is not downloaded.
	ErrNoArtwork = errors.New("quiz: artwork not downloaded")
	// ErrInvalidNames means the wrong names are not three other Pokémon of the list.
	ErrInvalidNames = errors.New("quiz: need 3 different names of other listed pokemon")
)

// Files are the images of the quiz (implemented by images.Store).
type Files interface {
	Artwork(pokemonID int64) ([]byte, error)
	SaveSilhouette(name string, data []byte) error
	HasSilhouette(name string) bool
	RemoveSilhouette(name string) error
}

// Create makes a quiz about pokemonID offering its name and wrong, and returns
// its id. The silhouette is drawn before the transaction; no quiz is stored
// when it cannot be.
func (s *Service) Create(ctx context.Context, pokemonID int64, wrong []string, enabled bool) (int64, error) {
	if s.files == nil {
		return 0, ErrNoImages
	}
	answer, ok, err := s.store.FindPokemon(ctx, pokemonID)
	if err != nil {
		return 0, fmt.Errorf("create quiz: %w", err)
	}
	if !ok || !answer.Visible {
		return 0, ErrUnknownPokemon
	}
	options := []db.QuizOption{{Name: answer.Name, Correct: true}}
	seen := map[string]bool{answer.Name: true}
	for _, name := range wrong {
		p, ok, err := s.store.FindPokemonByName(ctx, name)
		if err != nil {
			return 0, fmt.Errorf("create quiz: %w", err)
		}
		if !ok || !p.Visible || seen[name] {
			return 0, ErrInvalidNames
		}
		seen[name] = true
		options = append(options, db.QuizOption{Name: name})
	}
	if len(options) != WrongNames+1 {
		return 0, ErrInvalidNames
	}
	if answer.ImageStatus != images.StatusCached {
		return 0, ErrNoArtwork
	}
	if err := shuffle(options); err != nil {
		return 0, fmt.Errorf("create quiz: %w", err)
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, fmt.Errorf("create quiz: %w", err)
	}
	name := hex.EncodeToString(b[:]) + ".png"
	if err := s.draw(pokemonID, name); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, ErrNoArtwork
		}
		return 0, fmt.Errorf("create quiz: %w", err)
	}
	var id int64
	err = s.store.InTx(ctx, func(tx *sql.Tx) (err error) {
		id, err = db.InsertQuizTx(ctx, tx, db.Quiz{PokemonID: pokemonID, Silhouette: name, Enabled: enabled, CreatedAt: s.clk.Now().UnixMilli()}, options)
		return err
	})
	if err != nil {
		if rmErr := s.files.RemoveSilhouette(name); rmErr != nil {
			s.log.WarnContext(ctx, "silhouette of a failed quiz left behind", "error", rmErr)
		}
		return 0, fmt.Errorf("create quiz: %w", err)
	}
	return id, nil
}

// draw writes the silhouette of pokemonID as quiz/{name}.
func (s *Service) draw(pokemonID int64, name string) error {
	art, err := s.files.Artwork(pokemonID)
	if err != nil {
		return err
	}
	out, err := Silhouette(art)
	if err != nil {
		return fmt.Errorf("pokemon %d: %w", pokemonID, err)
	}
	return s.files.SaveSilhouette(name, out)
}

// shuffle orders o at random. Options are shuffled because their ids are given
// in this order, so neither the order nor the ids point at the answer.
func shuffle[T any](o []T) error {
	for i := len(o) - 1; i > 0; i-- {
		j, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return fmt.Errorf("shuffle: %w", err)
		}
		o[i], o[j.Int64()] = o[j.Int64()], o[i]
	}
	return nil
}

// Get returns a quiz and its options, the right one marked; ErrNotFound.
func (s *Service) Get(ctx context.Context, id int64) (db.Quiz, []db.QuizOption, error) {
	q, ok, err := s.store.Quiz(ctx, id)
	if err != nil {
		return db.Quiz{}, nil, err
	}
	if !ok {
		return db.Quiz{}, nil, ErrNotFound
	}
	options, err := s.store.QuizOptions(ctx, id)
	if err != nil {
		return db.Quiz{}, nil, err
	}
	return q, options, nil
}

// ImageURL is where the silhouette of q is served.
func (s *Service) ImageURL(q db.Quiz) string { return s.silhouetteURL(q.Silhouette) }

// SetEnabled switches a quiz on or off; ErrNotFound.
func (s *Service) SetEnabled(ctx context.Context, id int64, enabled bool) error {
	ok, err := s.store.SetQuizEnabled(ctx, id, enabled, s.clk.Now().UnixMilli())
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// Quizzes returns up to limit quizzes with their answers counted, newest first,
// older than beforeID (0 = from the newest). state is a db.Quiz* state, "" = all.
func (s *Service) Quizzes(ctx context.Context, beforeID int64, state string, limit int) ([]db.QuizStats, error) {
	return s.store.QuizzesWithStats(ctx, beforeID, state, limit)
}

// Ready reports whether quizzes can be created (the image cache is on).
func (s *Service) Ready() bool { return s.files != nil }

// ThumbURL is where the thumbnail of a Pokémon's artwork is served.
func (s *Service) ThumbURL(pokemonID int64) string {
	return s.cfg.ImageBaseURL + "/thumb/" + strconv.FormatInt(pokemonID, 10) + ".png"
}

// Stats returns one quiz with its answers counted; ErrNotFound.
func (s *Service) Stats(ctx context.Context, id int64) (db.QuizStats, error) {
	rows, err := s.store.QuizzesWithStats(ctx, id+1, "", 1)
	if err != nil {
		return db.QuizStats{}, err
	}
	if len(rows) == 0 || rows[0].ID != id {
		return db.QuizStats{}, ErrNotFound
	}
	return rows[0], nil
}
