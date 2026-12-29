// SPDX-License-Identifier: AGPL-3.0-only
// Package web embeds only production assets. Run npm run build before go build.
package web

import "embed"

//go:embed dist static/fonts static/icons static/og-image.png
var FS embed.FS
