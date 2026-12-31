package handlers

import "testing"

func TestLoadPrimaryProfiles(t *testing.T) {
	pool := insightsTestPool(t)
	ctx := t.Context()
	for _, sql := range []string{
		`INSERT INTO users (id, username, email, role) VALUES
			(1, 'laura01', 'laura@example.com', 'user'), (2, 'bob02', 'bob@example.com', 'user'),
			(3, 'empty03', 'empty@example.com', 'user'), (4, 'blank04', 'blank@example.com', 'user')`,
		`INSERT INTO user_profiles (id, user_id, name, avatar, is_primary, created_at) VALUES
			('kid', 1, 'Kid', '', FALSE, '2026-01-01'),
			('laura', 1, 'Laura', '', TRUE, '2026-01-02'),
			('older', 2, 'Older', '', FALSE, '2026-01-01'),
			('newer', 2, 'Newer', '', FALSE, '2026-01-02'),
			('blank', 4, '  ', '', TRUE, '2026-01-01')`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}

	h := &AdminHandler{pool: pool}
	got, err := h.loadPrimaryProfiles(ctx, []int{1, 2, 3, 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("profiles = %v, want accounts 1 and 2 only", got)
	}
	if got[1] == nil || got[1].ID != "laura" || got[1].Name != "Laura" {
		t.Errorf("account 1 = %+v, want its primary profile", got[1])
	}
	if got[2] == nil || got[2].ID != "older" {
		t.Errorf("account 2 = %+v, want its oldest profile when none is primary", got[2])
	}
}
