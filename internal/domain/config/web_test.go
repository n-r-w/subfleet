//go:build !integration

package config

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestWebConfigResolveListener checks primary reuse, dedicated listener defaults, network selection, and collisions.
func TestWebConfigResolveListener(t *testing.T) {
	t.Parallel()

	const (
		primaryPort    = 7337
		defaultWebPort = 7338
	)

	// Arrange web configurations covering primary reuse, loopback/LAN modes, IPv6 normalization, and collisions.
	cases := []struct {
		name        string
		web         WebConfig
		primaryPort int
		want        WebListener
		wantError   string
	}{
		{
			name: "omitted web reuses primary listener",
			web: WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			primaryPort: primaryPort,
			want: WebListener{
				Dedicated: false,
				Mode:      WebModeLocal,
				Host:      Loopback,
				Port:      primaryPort,
				Network:   "tcp4",
			},
			wantError: "",
		},
		{
			name: "omitted web reuses ephemeral primary listener",
			web: WebConfig{
				Host: "",
				Port: mo.None[int](),
			},
			primaryPort: 0,
			want: WebListener{
				Dedicated: false,
				Mode:      WebModeLocal,
				Host:      Loopback,
				Port:      0,
				Network:   "tcp4",
			},
			wantError: "",
		},
		{
			name: "explicit loopback without port reuses primary listener",
			web: WebConfig{
				Host: Loopback,
				Port: mo.None[int](),
			},
			primaryPort: primaryPort,
			want: WebListener{
				Dedicated: false,
				Mode:      WebModeLocal,
				Host:      Loopback,
				Port:      primaryPort,
				Network:   "tcp4",
			},
			wantError: "",
		},
		{
			name: "explicit loopback with same primary port reuses primary listener",
			web: WebConfig{
				Host: Loopback,
				Port: mo.Some(primaryPort),
			},
			primaryPort: primaryPort,
			want: WebListener{
				Dedicated: false,
				Mode:      WebModeLocal,
				Host:      Loopback,
				Port:      primaryPort,
				Network:   "tcp4",
			},
			wantError: "",
		},
		{
			name: "omitted host with same primary port reuses primary listener",
			web: WebConfig{
				Host: "",
				Port: mo.Some(primaryPort),
			},
			primaryPort: primaryPort,
			want: WebListener{
				Dedicated: false,
				Mode:      WebModeLocal,
				Host:      Loopback,
				Port:      primaryPort,
				Network:   "tcp4",
			},
			wantError: "",
		},
		{
			name: "ephemeral web port with ephemeral primary allocates dedicated loopback listener",
			web: WebConfig{
				Host: "",
				Port: mo.Some(0),
			},
			primaryPort: 0,
			want: WebListener{
				Dedicated: true,
				Mode:      WebModeLocal,
				Host:      Loopback,
				Port:      0,
				Network:   "tcp4",
			},
			wantError: "",
		},
		{
			name: "explicit loopback ephemeral web port with ephemeral primary allocates dedicated listener",
			web: WebConfig{
				Host: Loopback,
				Port: mo.Some(0),
			},
			primaryPort: 0,
			want: WebListener{
				Dedicated: true,
				Mode:      WebModeLocal,
				Host:      Loopback,
				Port:      0,
				Network:   "tcp4",
			},
			wantError: "",
		},
		{
			name: "omitted host with distinct port allocates dedicated loopback listener",
			web: WebConfig{
				Host: "",
				Port: mo.Some(8080),
			},
			primaryPort: primaryPort,
			want: WebListener{
				Dedicated: true,
				Mode:      WebModeLocal,
				Host:      Loopback,
				Port:      8080,
				Network:   "tcp4",
			},
			wantError: "",
		},
		{
			name: "ipv6 loopback defaults to dedicated local tcp6 listener",
			web: WebConfig{
				Host: "::1",
				Port: mo.None[int](),
			},
			primaryPort: primaryPort,
			want: WebListener{
				Dedicated: true,
				Mode:      WebModeLocal,
				Host:      "::1",
				Port:      defaultWebPort,
				Network:   "tcp6",
			},
			wantError: "",
		},
		{
			name: "alternate ipv4 loopback defaults to dedicated local tcp4 listener",
			web: WebConfig{
				Host: "127.0.0.2",
				Port: mo.None[int](),
			},
			primaryPort: primaryPort,
			want: WebListener{
				Dedicated: true,
				Mode:      WebModeLocal,
				Host:      "127.0.0.2",
				Port:      defaultWebPort,
				Network:   "tcp4",
			},
			wantError: "",
		},
		{
			name: "ipv4-mapped loopback normalizes and reuses primary listener",
			web: WebConfig{
				Host: "::ffff:127.0.0.1",
				Port: mo.None[int](),
			},
			primaryPort: primaryPort,
			want: WebListener{
				Dedicated: false,
				Mode:      WebModeLocal,
				Host:      Loopback,
				Port:      primaryPort,
				Network:   "tcp4",
			},
			wantError: "",
		},
		{
			name: "ipv4 wildcard defaults to dedicated lan tcp4 listener",
			web: WebConfig{
				Host: "0.0.0.0",
				Port: mo.None[int](),
			},
			primaryPort: primaryPort,
			want: WebListener{
				Dedicated: true,
				Mode:      WebModeLAN,
				Host:      "0.0.0.0",
				Port:      defaultWebPort,
				Network:   "tcp4",
			},
			wantError: "",
		},
		{
			name: "ipv6 wildcard defaults to dedicated dual-stack lan tcp listener",
			web: WebConfig{
				Host: "::",
				Port: mo.None[int](),
			},
			primaryPort: primaryPort,
			want: WebListener{
				Dedicated: true,
				Mode:      WebModeLAN,
				Host:      "::",
				Port:      defaultWebPort,
				Network:   "tcp",
			},
			wantError: "",
		},
		{
			name: "explicit lan ipv4 uses tcp4",
			web: WebConfig{
				Host: "192.168.1.25",
				Port: mo.Some(9000),
			},
			primaryPort: primaryPort,
			want: WebListener{
				Dedicated: true,
				Mode:      WebModeLAN,
				Host:      "192.168.1.25",
				Port:      9000,
				Network:   "tcp4",
			},
			wantError: "",
		},
		{
			name: "explicit non-wildcard ipv6 uses tcp6",
			web: WebConfig{
				Host: "2001:db8::1",
				Port: mo.Some(9001),
			},
			primaryPort: primaryPort,
			want: WebListener{
				Dedicated: true,
				Mode:      WebModeLAN,
				Host:      "2001:db8::1",
				Port:      9001,
				Network:   "tcp6",
			},
			wantError: "",
		},
		{
			name: "ipv4 wildcard with ephemeral ports does not collide",
			web: WebConfig{
				Host: "0.0.0.0",
				Port: mo.Some(0),
			},
			primaryPort: 0,
			want: WebListener{
				Dedicated: true,
				Mode:      WebModeLAN,
				Host:      "0.0.0.0",
				Port:      0,
				Network:   "tcp4",
			},
			wantError: "",
		},
		{
			name: "ipv4 wildcard colliding with explicit primary port fails",
			web: WebConfig{
				Host: "0.0.0.0",
				Port: mo.Some(primaryPort),
			},
			primaryPort: primaryPort,
			want:        WebListener{},
			wantError:   "collides",
		},
		{
			name: "ipv4 wildcard colliding with default web port matching primary fails",
			web: WebConfig{
				Host: "0.0.0.0",
				Port: mo.None[int](),
			},
			primaryPort: defaultWebPort,
			want:        WebListener{},
			wantError:   "collides",
		},
		{
			name: "ipv6 wildcard colliding with primary port fails",
			web: WebConfig{
				Host: "::",
				Port: mo.Some(primaryPort),
			},
			primaryPort: primaryPort,
			want:        WebListener{},
			wantError:   "collides",
		},
		{
			name: "ipv4-mapped wildcard colliding with primary port fails",
			web: WebConfig{
				Host: "::ffff:0.0.0.0",
				Port: mo.Some(primaryPort),
			},
			primaryPort: primaryPort,
			want:        WebListener{},
			wantError:   "collides",
		},
		{
			name: "ipv6 zone id is rejected",
			web: WebConfig{
				Host: "fe80::1%eth0",
				Port: mo.None[int](),
			},
			primaryPort: primaryPort,
			want:        WebListener{},
			wantError:   "zone",
		},
		{
			name: "hostname is rejected",
			web: WebConfig{
				Host: "localhost",
				Port: mo.None[int](),
			},
			primaryPort: primaryPort,
			want:        WebListener{},
			wantError:   "IP address",
		},
		{
			name: "out of range port is rejected",
			web: WebConfig{
				Host: "",
				Port: mo.Some(65536),
			},
			primaryPort: primaryPort,
			want:        WebListener{},
			wantError:   "server.web.port",
		},
		{
			name: "negative port is rejected",
			web: WebConfig{
				Host: "",
				Port: mo.Some(-1),
			},
			primaryPort: primaryPort,
			want:        WebListener{},
			wantError:   "server.web.port",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by resolving the listener configuration.
			got, err := tc.web.ResolveListener(tc.primaryPort, defaultWebPort)

			// Assert either the expected resolution error or the resolved listener settings.
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}
