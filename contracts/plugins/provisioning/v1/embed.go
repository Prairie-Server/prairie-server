// Package provisioningv1 carries the operator-facing provisioning schema.
package provisioningv1

import _ "embed"

// Schema describes the deployment document consumed through PRAIRIE_CONFIG or
// PRAIRIE_CONFIG_FILE, and through PRAIRIE_PLUGINS or PRAIRIE_PLUGINS_FILE, the names it
// had when it declared plugins alone.
//
//go:embed schema.json
var Schema []byte
