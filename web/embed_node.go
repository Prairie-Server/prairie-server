//go:build prairie_node

package web

import "embed"

// DistFS is empty in the transcode node build (tag prairie_node), which serves
// no web app.
var DistFS embed.FS
