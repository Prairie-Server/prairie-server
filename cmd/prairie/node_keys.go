package main

import (
	"fmt"
	"strings"

	"github.com/prairie-server/prairie-server/internal/envutil"
	"github.com/prairie-server/prairie-server/internal/nodepool"
	"github.com/prairie-server/prairie-server/internal/transcodenode"
)

// transcodeNodeKey reads and validates PRAIRIE_NODE_KEY, or the file
// PRAIRIE_NODE_KEY_FILE names. A transcode node refuses to start without one, or
// with one that is not a well-formed node key: it could verify nothing, so
// every request to it would fail.
func transcodeNodeKey(getenv func(string) string) (string, error) {
	key, usedVar, err := envutil.LookupSecret(getenv, transcodenode.EnvNodeKey)
	if err != nil {
		return "", err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "", fmt.Errorf("%s is required: issue this node a key in the admin node settings", usedVar)
	}
	if _, err := nodepool.ParseNodeKey(key); err != nil {
		return "", fmt.Errorf("%s is malformed (%w); copy the key the admin node settings issued", usedVar, err)
	}
	return key, nil
}
