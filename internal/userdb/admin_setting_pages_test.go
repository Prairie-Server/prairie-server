package userdb

import (
	"testing"

	"github.com/prairie-server/prairie-server/internal/userstore/storetest"
)

// TestSQLiteAdminSettingValuePages runs the filtered administrator settings
// page conformance test; the Postgres backend runs it in
// internal/userstore/pgstore.
func TestSQLiteAdminSettingValuePages(t *testing.T) {
	storetest.RunAdminSettingValuePages(t, newConformanceStore(t))
}
