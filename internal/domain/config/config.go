package config

// Loopback is the only address on which the daemon listens.
const Loopback = "127.0.0.1"

// Config contains validated startup settings for the daemon.
type Config struct {
	Port     int
	StateDir string
	Callers  Callers
}
