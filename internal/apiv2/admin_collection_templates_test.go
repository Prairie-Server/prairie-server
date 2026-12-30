package apiv2

import (
	"context"

	"github.com/prairie-server/prairie-server/internal/collections/templates"
)

func (f *fakeAdminCollections) AdminCollectionTemplateCatalog(context.Context) templates.Catalog {
	panic("unused")
}
