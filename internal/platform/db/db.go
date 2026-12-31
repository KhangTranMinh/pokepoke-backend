// Package db opens the SQLite database (docs/design.md §4), runs the embedded
// goose migrations and exposes the sqlc queries.
//
// SQLite allows a single writer, so the DB has two pools: Write holds exactly
// one connection (writers queue inside database/sql instead of hitting
// SQLITE_BUSY) and Read is a separate pool of read-only connections.
package db

// Tầng dữ liệu, tương đương RoomDatabase. Cả "database server" chỉ là một file SQLite trên đĩa VPS,
// giống SQLite trong app, không có MySQL / Postgres chạy riêng.
//
// Ba thư mục liên quan:
//   migrations/*.sql  schema, chạy tự động lúc khởi động (như Room Migration). Không sửa file đã merge, chỉ thêm file mới.
//   queries/*.sql     câu SQL viết tay (như @Query trong DAO).
//   sqlc/*.go         code Go SINH RA từ hai thư mục trên bằng `make sqlc` (như DAO_Impl). Không sửa tay.
// Các file còn lại trong package db bọc code sinh ra thành hàm dễ dùng cho service.

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"strings"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // registers the pure-Go "sqlite" driver (no cgo)

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// //go:embed nhét file .sql vào trong binary (như assets trong APK), nên deploy chỉ cần chép một file.
//
//go:embed migrations/*.sql
var migrationsFS embed.FS

const (
	driverName  = "sqlite"
	readPoolMax = 4

	// CatalogSyncedKey is the sync_state key written (by the catalog sync, B04)
	// after a successful catalog sync. Its presence is what "catalog synced"
	// means for /health/ready.
	CatalogSyncedKey = "catalog_synced_at"
)

// DB is the pair of connection pools plus ready-made query sets.
//
// Vì sao hai pool: SQLite chỉ cho một nơi ghi tại một thời điểm. Pool ghi có đúng 1 kết nối nên các lệnh ghi
// tự xếp hàng; pool đọc có 4 kết nối, và nhờ chế độ WAL, đọc không phải chờ ghi.
type DB struct {
	Write *sql.DB // exactly 1 connection; every INSERT / UPDATE / DELETE goes here
	Read  *sql.DB // read-only pool

	WriteQ *sqlc.Queries // queries bound to Write
	ReadQ  *sqlc.Queries // queries bound to Read
}

// dsn builds a modernc.org/sqlite DSN. Pragmas are applied to every new connection.
func dsn(path string, extra ...string) string {
	// WAL: ghi vào file phụ .db-wal trước, đọc và ghi không chặn nhau.
	// foreign_keys: SQLite mặc định TẮT khóa ngoại; phải bật thì ON DELETE CASCADE mới có tác dụng.
	pragmas := append([]string{
		"busy_timeout(5000)",
		"journal_mode(WAL)",
		"foreign_keys(ON)",
		"synchronous(NORMAL)",
	}, extra...)
	q := url.Values{}
	for _, p := range pragmas {
		q.Add("_pragma", p)
	}
	u := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: q.Encode()}
	return u.String()
}

// Open opens (creating it if needed) the database file at path. It does not
// migrate; call Migrate afterwards.
func Open(ctx context.Context, path string) (*DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("open db: empty path")
	}

	w, err := sql.Open(driverName, dsn(path))
	if err != nil {
		return nil, fmt.Errorf("open write pool: %w", err)
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	if err := w.PingContext(ctx); err != nil {
		_ = w.Close()
		return nil, fmt.Errorf("connect write pool %q: %w", path, err)
	}

	// The write pool has created the file, so read connections can open it.
	r, err := sql.Open(driverName, dsn(path, "query_only(ON)"))
	if err != nil {
		_ = w.Close()
		return nil, fmt.Errorf("open read pool: %w", err)
	}
	r.SetMaxOpenConns(readPoolMax)
	r.SetMaxIdleConns(readPoolMax)
	if err := r.PingContext(ctx); err != nil {
		_ = w.Close()
		_ = r.Close()
		return nil, fmt.Errorf("connect read pool %q: %w", path, err)
	}

	return &DB{Write: w, Read: r, WriteQ: sqlc.New(w), ReadQ: sqlc.New(r)}, nil
}

// Reading returns the queries of the read pool, for packages that use the sqlc
// queries directly.
func (d *DB) Reading() *sqlc.Queries { return d.ReadQ }

// Close closes both pools.
func (d *DB) Close() error {
	return errors.Join(d.Write.Close(), d.Read.Close())
}

// Migrate applies every pending embedded migration (forward-only). Running it
// again on an up-to-date database is a no-op.
func (d *DB) Migrate(ctx context.Context) error {
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("migrations fs: %w", err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, d.Write, sub)
	if err != nil {
		return fmt.Errorf("create migration provider: %w", err)
	}
	if _, err := p.Up(ctx); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// CatalogSynced reports whether the catalog has been synced at least once
// (a sync_state row for CatalogSyncedKey exists). An error means the database
// could not be queried.
func (d *DB) CatalogSynced(ctx context.Context) (bool, error) {
	_, err := d.ReadQ.GetSyncState(ctx, CatalogSyncedKey)
	switch {
	case err == nil:
		return true, nil
	// "Không có dòng nào" được database/sql báo bằng lỗi ErrNoRows. Ở đây đó là kết quả bình thường (chưa sync).
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	default:
		return false, fmt.Errorf("read sync state: %w", err)
	}
}
