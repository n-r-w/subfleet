//go:build !integration

package config

import (
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
)

// TestWebServerYAML checks strict YAML parsing, IP normalization, and listener validation for server.web.
func TestWebServerYAML(t *testing.T) {
	t.Parallel()

	// Arrange YAML documents exercising omitted, valid, normalized, malformed, and colliding server.web blocks.
	cases := []struct {
		name      string
		yaml      string
		want      policy.WebConfig
		wantError string
	}{
		{
			name: "omitted server.web",
			yaml: "server: {port: 7337}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "",
		},
		{
			name: "empty server.web mapping",
			yaml: "server: {web: {}}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "",
		},
		{
			name: "explicit empty host string",
			yaml: `server: {web: {host: "", port: 8080}}`,
			want: policy.WebConfig{
				Host: "",
				Port: mo.Some(8080),
			},
			wantError: "",
		},
		{
			name: "explicit loopback host and same port",
			yaml: `server: {port: 7337, web: {host: "127.0.0.1", port: 7337}}`,
			want: policy.WebConfig{
				Host: policy.Loopback,
				Port: mo.Some(7337),
			},
			wantError: "",
		},
		{
			name: "ephemeral web port with ephemeral primary port",
			yaml: "server: {port: 0, web: {port: 0}}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.Some(0),
			},
			wantError: "",
		},
		{
			name: "ipv6 loopback host",
			yaml: `server: {web: {host: "::1"}}`,
			want: policy.WebConfig{
				Host: "::1",
				Port: mo.None[int](),
			},
			wantError: "",
		},
		{
			name: "alternate ipv4 loopback host",
			yaml: `server: {web: {host: "127.0.0.2"}}`,
			want: policy.WebConfig{
				Host: "127.0.0.2",
				Port: mo.None[int](),
			},
			wantError: "",
		},
		{
			name: "lan ipv4 wildcard",
			yaml: `server: {web: {host: "0.0.0.0"}}`,
			want: policy.WebConfig{
				Host: "0.0.0.0",
				Port: mo.None[int](),
			},
			wantError: "",
		},
		{
			name: "lan ipv6 wildcard",
			yaml: `server: {web: {host: "::"}}`,
			want: policy.WebConfig{
				Host: "::",
				Port: mo.None[int](),
			},
			wantError: "",
		},
		{
			name: "lan explicit ipv4 and port",
			yaml: `server: {web: {host: "192.168.1.10", port: 8080}}`,
			want: policy.WebConfig{
				Host: "192.168.1.10",
				Port: mo.Some(8080),
			},
			wantError: "",
		},
		{
			name: "lan explicit ipv6 canonicalized",
			yaml: `server: {web: {host: "2001:0db8::0001", port: 8080}}`,
			want: policy.WebConfig{
				Host: "2001:db8::1",
				Port: mo.Some(8080),
			},
			wantError: "",
		},
		{
			name: "ipv4-mapped loopback normalizes to 127.0.0.1",
			yaml: `server: {web: {host: "::ffff:127.0.0.1"}}`,
			want: policy.WebConfig{
				Host: "127.0.0.1",
				Port: mo.None[int](),
			},
			wantError: "",
		},
		{
			name: "ipv4-mapped wildcard normalizes to 0.0.0.0",
			yaml: `server: {web: {host: "::ffff:0.0.0.0", port: 8080}}`,
			want: policy.WebConfig{
				Host: "0.0.0.0",
				Port: mo.Some(8080),
			},
			wantError: "",
		},
		{
			name: "wildcard ephemeral ports do not collide",
			yaml: `server: {port: 0, web: {host: "0.0.0.0", port: 0}}`,
			want: policy.WebConfig{
				Host: "0.0.0.0",
				Port: mo.Some(0),
			},
			wantError: "",
		},
		{
			name: "valid alias and merge inside server.web",
			yaml: "defaults: &w {host: '0.0.0.0'}\nserver: {web: {<<: *w, port: 8080}}",
			want: policy.WebConfig{
				Host: "0.0.0.0",
				Port: mo.Some(8080),
			},
			wantError: "",
		},
		{
			name: "null server.web",
			yaml: "server: {web: null}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web",
		},
		{
			name: "scalar string server.web",
			yaml: `server: {web: "0.0.0.0"}`,
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web",
		},
		{
			name: "sequence server.web",
			yaml: "server: {web: [7338]}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web",
		},
		{
			name: "unknown key in server.web",
			yaml: "server: {web: {unknown_key: true}}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "unknown_key",
		},
		{
			name: "unknown key via merge in server.web",
			yaml: "extra: &e {bad_opt: 1}\nserver: {web: {<<: *e}}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "bad_opt",
		},
		{
			name: "null server.web.port",
			yaml: "server: {web: {port: null}}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web.port",
		},
		{
			name: "string server.web.port",
			yaml: `server: {web: {port: "7338"}}`,
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web.port",
		},
		{
			name: "float server.web.port",
			yaml: "server: {web: {port: 7338.0}}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web.port",
		},
		{
			name: "boolean server.web.port",
			yaml: "server: {web: {port: true}}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web.port",
		},
		{
			name: "negative server.web.port",
			yaml: "server: {web: {port: -1}}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web.port",
		},
		{
			name: "out of range server.web.port",
			yaml: "server: {web: {port: 65536}}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web.port",
		},
		{
			name: "null server.web.host",
			yaml: "server: {web: {host: null}}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web.host",
		},
		{
			name: "integer server.web.host",
			yaml: "server: {web: {host: 127}}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web.host",
		},
		{
			name: "boolean server.web.host",
			yaml: "server: {web: {host: false}}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web.host",
		},
		{
			name: "mapping server.web.host",
			yaml: "server: {web: {host: {}}}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web.host",
		},
		{
			name: "sequence server.web.host",
			yaml: "server: {web: {host: [127.0.0.1]}}",
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web.host",
		},
		{
			name: "ipv6 zone id rejected",
			yaml: `server: {web: {host: "fe80::1%eth0"}}`,
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "zone",
		},
		{
			name: "localhost hostname rejected",
			yaml: `server: {web: {host: "localhost"}}`,
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web.host",
		},
		{
			name: "domain hostname rejected",
			yaml: `server: {web: {host: "example.com"}}`,
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web.host",
		},
		{
			name: "host with port rejected",
			yaml: `server: {web: {host: "127.0.0.1:7338"}}`,
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "server.web.host",
		},
		{
			name: "ipv4 wildcard collides with primary port",
			yaml: `server: {port: 7337, web: {host: "0.0.0.0", port: 7337}}`,
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "collides",
		},
		{
			name: "ipv6 wildcard collides with primary port",
			yaml: `server: {port: 7337, web: {host: "::", port: 7337}}`,
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "collides",
		},
		{
			name: "ipv4 wildcard default port collides with primary port 7338",
			yaml: `server: {port: 7338, web: {host: "0.0.0.0"}}`,
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "collides",
		},
		{
			name: "ipv4-mapped wildcard collides with primary port",
			yaml: `server: {port: 7337, web: {host: "::ffff:0.0.0.0", port: 7337}}`,
			want: policy.WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			wantError: "collides",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act through YAML decoding and startup validation.
			doc := defaultDocument()
			err := fields.Decode(strings.NewReader(tc.yaml), &doc)
			var cfg policy.Config
			if err == nil {
				cfg, err = doc.validate("/isolated-config", decoders{})
			}

			// Assert either the expected validation error or the normalized WebConfig.
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, cfg.Web)
		})
	}
}
