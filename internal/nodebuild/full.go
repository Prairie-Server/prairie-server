//go:build !prairie_node

// Package nodebuild reports whether this binary is a transcode node build.
package nodebuild

// Node reports a transcode node build (tag prairie_node); see node.go.
const Node = false
