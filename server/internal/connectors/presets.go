package connectors

// Preset is a provider's OAuth endpoints. Presets carry no credentials: the
// operator registers an OAuth app with the provider and enters its client id
// and secret (callback: <BASE_URL>/_hoard/api/v1/connectors/oauth/callback).
type Preset struct {
	Name     string       `json:"name"`
	AuthURL  string       `json:"authUrl"`
	TokenURL string       `json:"tokenUrl"`
	BaseURL  string       `json:"baseUrl"`
	Scopes   []string     `json:"scopes"`
	Options  OAuthOptions `json:"options"`
	Docs     string       `json:"docs"`
}

// OAuthOptions are provider quirks.
type OAuthOptions struct {
	// ScopeSeparator joins scopes in the authorize URL (default " ").
	ScopeSeparator string `json:"scopeSeparator,omitempty"`
	// AuthParams are extra authorize-URL parameters (e.g. Google's
	// access_type=offline to get a refresh token).
	AuthParams map[string]string `json:"authParams,omitempty"`
	// TokenAuth is how the client authenticates at the token endpoint:
	// "post" (client_id/client_secret in the form, default) or "basic".
	TokenAuth string `json:"tokenAuth,omitempty"`
}

// Presets are the built-in providers.
var Presets = map[string]Preset{
	"github": {
		Name:     "github",
		AuthURL:  "https://github.com/login/oauth/authorize",
		TokenURL: "https://github.com/login/oauth/access_token",
		BaseURL:  "https://api.github.com",
		Scopes:   []string{"read:user"},
		Docs:     "https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/creating-an-oauth-app",
	},
	"slack": {
		Name:     "slack",
		AuthURL:  "https://slack.com/oauth/v2/authorize",
		TokenURL: "https://slack.com/api/oauth.v2.access",
		BaseURL:  "https://slack.com/api",
		Scopes:   []string{"channels:read", "channels:history"},
		Options:  OAuthOptions{ScopeSeparator: ","},
		Docs:     "https://api.slack.com/authentication/oauth-v2",
	},
	"linear": {
		Name:     "linear",
		AuthURL:  "https://linear.app/oauth/authorize",
		TokenURL: "https://api.linear.app/oauth/token",
		BaseURL:  "https://api.linear.app",
		Scopes:   []string{"read"},
		Options:  OAuthOptions{ScopeSeparator: ","},
		Docs:     "https://linear.app/developers/oauth-2-0-authentication",
	},
	"google": {
		Name:     "google",
		AuthURL:  "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL: "https://oauth2.googleapis.com/token",
		BaseURL:  "https://www.googleapis.com",
		Scopes:   []string{"openid", "email"},
		Options:  OAuthOptions{AuthParams: map[string]string{"access_type": "offline", "prompt": "consent"}},
		Docs:     "https://developers.google.com/identity/protocols/oauth2/web-server",
	},
}
