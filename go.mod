module github.com/johnnycube/archivist

go 1.26.10

// npm packages may ship Go sources (flatted does); keep them out of ./...
ignore ./frontend/node_modules

// Dependency policy: prefer a well-known, maintained library over hand-rolled
// protocol or crypto code. Direct dependencies and what they are for:
//   - lib/pq            PostgreSQL driver (database/sql), internal/adapters/postgres
//   - pressly/goose     schema migrations (migrations/*.sql)
//   - minio/minio-go    S3-compatible blob store, internal/adapters/blob
//   - x/crypto/argon2   password hashing, internal/adapters/crypto
//   - pquerna/otp       one-time codes (RFC 4226/6238) of the two-factor login, internal/adapters/crypto
//   - go-webauthn/webauthn  WebAuthn ceremonies of the passkey login, internal/adapters/webauthn
//   - descope/virtualwebauthn  an authenticator for the tests of it (webauthntest), test only
//   - wneessen/go-mail  SMTP client for the password reset mail, internal/adapters/smtp
//   - x/time/rate       request rate limiting
//   - x/net/html        HTML tokenizer: the text of a Mastodon status, providers/mastodon
//   - emersion/go-ical, go-vcard  calendar entries and contacts of a Google Takeout, providers/google
//   - coreos/go-oidc    OpenID Connect discovery + ID-token verification, internal/adapters/oidc
//   - x/oauth2          the authorization-code flow (PKCE) behind go-oidc
//   - prometheus/client_golang  /metrics: HTTP, import and queue metrics, Go runtime, internal/adapters/metrics
//   - go.yaml.in/yaml   reads internal/adapters/rest/openapi.yaml in the test that holds it to the routes, test only
// Dependencies are NOT vendored: go.sum pins them and builds fetch through the
// module proxy/cache. After changing this file run `go mod tidy` (`make tidy`).
//
// Possible future seams: riverqueue/river (Postgres job queue, behind the
// app.Jobs port), meilisearch-go (search), hashicorp/go-plugin (subprocess
// provider isolation).

require (
	github.com/coreos/go-oidc/v3 v3.22.0
	github.com/descope/virtualwebauthn v1.0.5
	github.com/emersion/go-ical v0.0.0-20261223184706-a50ced66ec10
	github.com/emersion/go-vcard v0.1.0
	github.com/go-webauthn/webauthn v0.18.2
	github.com/google/uuid v1.6.0
	github.com/lib/pq v1.12.3
	github.com/minio/minio-go/v7 v7.4.1
	github.com/pquerna/otp v1.5.0
	github.com/pressly/goose/v3 v3.30.2
	github.com/prometheus/client_golang v1.25.0
	github.com/wneessen/go-mail v0.8.2
	go.yaml.in/yaml/v3 v3.0.6
	golang.org/x/crypto v0.62.0
	golang.org/x/net v0.65.0
	golang.org/x/oauth2 v0.38.0
	golang.org/x/sys v0.51.0
	golang.org/x/time v0.16.0
)

require (
	github.com/beorn7/perks v1.0.1 // indirect
	github.com/boombuler/barcode v1.0.1-0.20190219062509-6c824513bacc // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/fxamacker/cbor/v2 v2.9.4 // indirect
	github.com/go-jose/go-jose/v4 v4.1.8 // indirect
	github.com/go-viper/mapstructure/v2 v2.5.0 // indirect
	github.com/go-webauthn/x v0.3.1 // indirect
	github.com/golang-jwt/jwt/v5 v5.3.1 // indirect
	github.com/google/go-tpm v0.9.8 // indirect
	github.com/klauspost/compress v1.20.4 // indirect
	github.com/klauspost/cpuid/v2 v2.4.1 // indirect
	github.com/klauspost/crc32 v1.3.0 // indirect
	github.com/mfridman/interpolate v0.2.0 // indirect
	github.com/minio/crc64nvme v1.1.1 // indirect
	github.com/minio/md5-simd v1.1.2 // indirect
	github.com/munnerz/goautoneg v0.0.0-20191010083416-a7dc8b61c822 // indirect
	github.com/philhofer/fwd v1.2.1 // indirect
	github.com/prometheus/client_model v0.6.3 // indirect
	github.com/prometheus/common v0.72.0 // indirect
	github.com/prometheus/procfs v0.23.0 // indirect
	github.com/rs/xid v1.6.0 // indirect
	github.com/teambition/rrule-go v1.8.2 // indirect
	github.com/tinylib/msgp v1.6.5 // indirect
	github.com/x448/float16 v0.8.4 // indirect
	github.com/zeebo/xxh3 v1.1.0 // indirect
	go.uber.org/multierr v1.11.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
	gopkg.in/ini.v1 v1.67.3 // indirect
)
