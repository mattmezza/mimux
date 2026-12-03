// SPDX-License-Identifier: AGPL-3.0-only
package auth

import "golang.org/x/oauth2"

func GoogleOAuthEndpoint() oauth2.Endpoint {
	return oauth2.Endpoint{
		AuthURL:  "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL: "https://oauth2.googleapis.com/token",
	}
}
