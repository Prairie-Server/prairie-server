package requests

import (
	"context"
	"errors"
	"strings"
)

const (
	fieldAutoscanConnection = "autoscan_connection_id"

	autoscanConnectionUnsupported = "This server can't reuse autoscan connections."
	autoscanConnectionMissing     = "That autoscan connection no longer exists."
	autoscanConnectionLinked      = "That autoscan connection already uses a request server."
	autoscanConnectionIncomplete  = "That autoscan connection has no saved address or API key."
)

// AutoscanConnection is a saved autoscan connection's address and decrypted
// key. Linked marks one that borrows both from a request server and so has
// none of its own to lend.
type AutoscanConnection struct {
	BaseURL string
	APIKey  string
	Linked  bool
}

// AutoscanConnectionLookup loads a saved autoscan connection by id. It returns
// ErrNotFound when there is none.
type AutoscanConnectionLookup interface {
	AutoscanConnection(ctx context.Context, id string) (AutoscanConnection, error)
}

// SetAutoscanConnectionLookup lets a request server take its address and key
// from a saved autoscan connection.
func (s *Service) SetAutoscanConnectionLookup(l AutoscanConnectionLookup) { s.autoscanConnections = l }

// ReusesAutoscanConnections reports whether AutoscanConnectionID is honored.
func (s *Service) ReusesAutoscanConnections() bool { return s.autoscanConnections != nil }

// applyAutoscanConnection replaces in's address and key with those of the
// autoscan connection it names, if any. Both always come from the connection:
// its key is never paired with an address the caller sent.
func (s *Service) applyAutoscanConnection(ctx context.Context, in *Integration) error {
	id := strings.TrimSpace(in.AutoscanConnectionID)
	if id == "" {
		return nil
	}
	refuse := func(message string) error {
		return &ValidationError{FieldErrors: map[string]string{fieldAutoscanConnection: message}}
	}
	if s.autoscanConnections == nil {
		return refuse(autoscanConnectionUnsupported)
	}
	conn, err := s.autoscanConnections.AutoscanConnection(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return refuse(autoscanConnectionMissing)
	}
	if err != nil {
		return err
	}
	if conn.Linked {
		return refuse(autoscanConnectionLinked)
	}
	key := strings.TrimSpace(conn.APIKey)
	if key == "" || strings.TrimSpace(conn.BaseURL) == "" {
		return refuse(autoscanConnectionIncomplete)
	}
	baseURL, err := NormalizeIntegrationBaseURL(conn.BaseURL)
	if err != nil {
		return err
	}
	in.BaseURL, in.BaseURLCleared, in.APIKeyRef = baseURL, false, key
	return nil
}
