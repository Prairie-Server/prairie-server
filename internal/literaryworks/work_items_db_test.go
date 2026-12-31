package literaryworks

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prairie-server/prairie-server/internal/catalog"
)

type statementCountTracer struct{ statements atomic.Int64 }

func (t *statementCountTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	t.statements.Add(1)
	return ctx
}

func (*statementCountTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// TestWorkItemsStatementBudgetDB pins what a work's detail costs, the same
// statements however many items it links, on one connection, and that each item
// gets its own files and saved position.
func TestWorkItemsStatementBudgetDB(t *testing.T) {
	setup := newLiteraryWorksTestPool(t)
	ctx := t.Context()
	prefix := fmt.Sprintf("work-items-budget-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		cleanup := context.Background()
		_, _ = setup.Exec(cleanup, `DELETE FROM literary_works WHERE work_id LIKE $1`, prefix+"%")
		_, _ = setup.Exec(cleanup, `DELETE FROM user_watch_progress WHERE media_item_id LIKE $1`, prefix+"%")
		_, _ = setup.Exec(cleanup, `DELETE FROM media_files WHERE content_id LIKE $1`, prefix+"%")
		_, _ = setup.Exec(cleanup, `DELETE FROM media_items WHERE content_id LIKE $1`, prefix+"%")
		_, _ = setup.Exec(cleanup, `DELETE FROM media_folders WHERE name = $1`, prefix)
		_, _ = setup.Exec(cleanup, `DELETE FROM users WHERE username = $1`, prefix)
	})
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := setup.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	var user, library int
	if err := setup.QueryRow(ctx, `INSERT INTO users(username,email,password_hash,role) VALUES($1,$2,'x','user') RETURNING id`, prefix, prefix+"@example.test").Scan(&user); err != nil {
		t.Fatal(err)
	}
	if err := setup.QueryRow(ctx, `INSERT INTO media_folders(type,name,enabled) VALUES('ebooks',$1,true) RETURNING id`, prefix).Scan(&library); err != nil {
		t.Fatal(err)
	}
	const profile = "reader"
	exec(`INSERT INTO user_profiles(id,user_id,name) VALUES($1,$2,'Reader')`, profile, user)

	// Each work links pairs of an ebook and an audiobook. Item i has i+1 files,
	// added in reverse path order, and a position that names it. The last pair
	// has no files and no position.
	addWork := func(name string, pairs int) string {
		workID := prefix + "-" + name
		exec(`INSERT INTO literary_works(work_id,canonical_title,normalized_title) VALUES($1,$1,$1)`, workID)
		for i := range pairs {
			for _, format := range []string{FormatEbook, FormatAudiobook} {
				id := fmt.Sprintf("%s-%s-%d", workID, format, i)
				exec(`INSERT INTO media_items(content_id,type,title,status,genres) VALUES($1,$2,$1,'released','{}')`, id, format)
				exec(`INSERT INTO media_item_libraries(content_id,media_folder_id) VALUES($1,$2)`, id, library)
				exec(`INSERT INTO literary_work_items(work_id,content_id,format_type,link_source) VALUES($1,$2,$3,'manual')`, workID, id, format)
				if i == pairs-1 {
					continue
				}
				var fileID int
				for n := i; n >= 0; n-- {
					if err := setup.QueryRow(ctx, `INSERT INTO media_files(media_folder_id,content_id,file_path,file_size) VALUES($1,$2,$3,$4) RETURNING id`,
						library, id, fmt.Sprintf("/%s/%d", id, n), 100+n).Scan(&fileID); err != nil {
						t.Fatal(err)
					}
				}
				exec(`INSERT INTO media_files(media_folder_id,content_id,file_path,missing_since) VALUES($1,$2,$3,now())`, library, id, "/"+id+"/missing")
				if format == FormatEbook {
					exec(`INSERT INTO ebook_reader_progress(user_id,profile_id,content_id,file_id,location,progress) VALUES($1,$2,$3,$4,'x',$5)`, user, profile, id, fileID, float64(i+1)/10)
				} else {
					exec(`INSERT INTO user_watch_progress(user_id,profile_id,media_item_id,position_seconds,duration_seconds) VALUES($1,$2,$3,$4,1000)`, user, profile, id, i+1)
				}
			}
		}
		return workID
	}
	small, large := addWork("small", 2), addWork("large", 5)

	// One connection: a query sent while rows are open would wait forever.
	config := setup.Config()
	config.MaxConns = 1
	tracer := &statementCountTracer{}
	config.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo := NewRepository(pool)

	read := func(workID string, pairs int, filter catalog.AccessFilter) int64 {
		t.Helper()
		readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		before := tracer.statements.Load()
		work, items, err := repo.GetWorkWithItems(readCtx, workID, filter)
		if err != nil {
			t.Fatal(err)
		}
		statements := tracer.statements.Load() - before
		if work.WorkID != workID || len(items) != 2*pairs {
			t.Fatalf("got work %q with %d items, want %q with %d", work.WorkID, len(items), workID, 2*pairs)
		}
		for n, item := range items {
			// Audiobooks sort before ebooks, then by content ID.
			format, i := FormatAudiobook, n
			if n >= pairs {
				format, i = FormatEbook, n-pairs
			}
			id := fmt.Sprintf("%s-%s-%d", workID, format, i)
			if item.ContentID != id || item.FormatType != format || item.LibraryID != library {
				t.Fatalf("item %d = %+v, want %s in library %d", n, item, id, library)
			}
			var paths, want []string
			for _, file := range item.Files {
				paths = append(paths, file.FilePath)
			}
			if i < pairs-1 {
				for f := range i + 1 {
					want = append(want, fmt.Sprintf("/%s/%d", id, f))
				}
			}
			if !slices.Equal(paths, want) {
				t.Errorf("%s files = %v, want %v", id, paths, want)
			}
			switch p := item.Progress; {
			case i == pairs-1 || filter.UserID == 0:
				if p != nil {
					t.Errorf("%s progress = %+v, want none", id, p)
				}
			case p == nil:
				t.Errorf("%s has no progress", id)
			case format == FormatEbook:
				if p.Kind != "reading" || p.Progress == nil || *p.Progress != float64(i+1)/10 {
					t.Errorf("%s progress = %+v, want reading at %v", id, p, float64(i+1)/10)
				}
			default:
				if p.Kind != "listening" || p.PositionSeconds == nil || *p.PositionSeconds != float64(i+1) {
					t.Errorf("%s progress = %+v, want listening at %d", id, p, i+1)
				}
			}
		}
		return statements
	}

	viewer := catalog.AccessFilter{UserID: user, ProfileID: profile}
	// The work, its items, their files, and one read of positions per format.
	for workID, pairs := range map[string]int{small: 2, large: 5} {
		if got := read(workID, pairs, viewer); got != 5 {
			t.Errorf("%s took %d statements, want 5", workID, got)
		}
		if got := read(workID, pairs, catalog.AccessFilter{}); got != 3 {
			t.Errorf("%s without a viewer took %d statements, want 3", workID, got)
		}
	}
}
