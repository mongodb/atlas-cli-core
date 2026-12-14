// Copyright 2025 MongoDB Inc
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package transport

import (
	"context"
	"net/http"
	"time"

	"github.com/mongodb/atlas-cli-core/config"
	"go.mongodb.org/atlas-sdk/v20250312029/auth/code"
	"go.mongodb.org/atlas/auth"
	"golang.org/x/oauth2"
)

//go:generate go tool go.uber.org/mock/mockgen -destination=mock_profile_provider.go -package=transport github.com/mongodb/atlas-cli-core/transport ProfileProvider

// ProfileProvider defines the interface for profile operations needed by HTTP client creation.
type ProfileProvider interface {
	AuthType() config.AuthMechanism
	PublicAPIKey() string
	PrivateAPIKey() string
	Token() (*auth.Token, error)
	ServiceAccountToken() (*auth.Token, error)
	AccessToken() string
	RefreshToken() string
	FreshRefreshToken() (string, error)
	SetAccessToken(string)
	SetRefreshToken(string)
	SetTokenExpiry(string)
	Save() error
	ClientID() string
	ClientSecret() string
	OpsManagerURL() string
	Service() string
	AuthServerIssuer() string
	SetAuthServerIssuer(string)
	AuthServerMetadata() *code.AuthServerMetadata
	SetAuthServerMetadata(*code.AuthServerMetadata)
}

func HTTPClient(version string, httpTransport http.RoundTripper) (*http.Client, error) {
	return HTTPClientFromProfile(config.Default(), version, httpTransport)
}

func HTTPClientFromProfile(profile ProfileProvider, version string, httpTransport http.RoundTripper) (*http.Client, error) {
	switch profile.AuthType() {
	case config.APIKeys:
		t := NewDigestTransport(profile.PublicAPIKey(), profile.PrivateAPIKey(), httpTransport)
		return t.Client()
	case config.UserAccount:
		token, err := profile.Token()
		if err != nil {
			return nil, err
		}
		if token == nil {
			return &http.Client{Transport: httpTransport}, nil
		}

		tr, err := NewAuthCodeTransport(profile, token, httpTransport, version)
		if err != nil {
			return nil, err
		}
		return &http.Client{Transport: tr}, nil
	case config.UserAccountLegacy:
		token, err := profile.Token()
		if err != nil {
			return nil, err
		}
		if token == nil {
			return &http.Client{Transport: httpTransport}, nil
		}

		flow, err := FlowWithConfig(profileServiceGetter{ProfileProvider: profile}, &http.Client{Transport: Default()}, version)
		if err != nil {
			return nil, err
		}
		tr, err := NewAccessTokenTransportWithConfig(token, httpTransport, flow, func(t *auth.Token) error {
			return SaveUserAccountLegacyToken(profile, t)
		})
		if err != nil {
			return nil, err
		}
		return &http.Client{Transport: tr}, nil
	case config.ServiceAccount:
		seed, err := profile.ServiceAccountToken()
		if err != nil {
			return nil, err
		}
		return NewServiceAccountClientWithHost(context.Background(), profile.ClientID(), profile.ClientSecret(), profile.OpsManagerURL(), version, seed,
			func(t *oauth2.Token) error {
				profile.SetAccessToken(t.AccessToken)
				profile.SetTokenExpiry(formatTokenExpiry(t.Expiry))
				return profile.Save()
			}), nil
	case config.NoAuth:
		fallthrough
	default:
		return &http.Client{Transport: httpTransport}, nil
	}
}

// SaveUserAccountLegacyToken persists a device-flow token and its expiry. A token
// without an expiry clears the stored one so it cannot outlive the token it described.
func SaveUserAccountLegacyToken(profile ProfileProvider, t *auth.Token) error {
	profile.SetAccessToken(t.AccessToken)
	profile.SetRefreshToken(t.RefreshToken)
	profile.SetTokenExpiry(formatTokenExpiry(t.Expiry))
	return profile.Save()
}

func formatTokenExpiry(expiry time.Time) string {
	if expiry.IsZero() {
		return ""
	}
	return expiry.Format(time.RFC3339)
}

type profileServiceGetter struct {
	ProfileProvider
}

func (p profileServiceGetter) AccountURL() string {
	if profile, ok := p.ProfileProvider.(interface{ AccountURL() string }); ok {
		return profile.AccountURL()
	}
	return ""
}
