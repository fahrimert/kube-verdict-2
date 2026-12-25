// Package config contains the manifests that the install command applies.
package config

import "embed"

// Files has one directory per purpose: crd and operator belong into the cluster
// with the operator, sandbox into the test cluster.
//
//go:embed crd/*.yaml operator/*.yaml sandbox/*.yaml
var Files embed.FS
