// Package config is the app's config (decision 0057).
package config

import (
	"errors"
	"net/netip"
	"time"
)

type Level string

type Config struct {
	CountriesAPIURL string
	Port            int    `env:"PORT"`
	APISecret       string `secret:"true" required:"true"`
	Debug           bool
	Timeout         time.Duration
	Origins         []string
	Level           Level
	Bind            netip.Addr
	Ratio           float64
	Server          struct {
		MaxConns uint16
	}
	Public struct {
		SiteName string `json:"siteName"`
	}
	internal string
}

func Default() Config {
	c := Config{CountriesAPIURL: "http://localhost:4000", Port: 3000, Timeout: 5 * time.Second}
	c.Public.SiteName = "Countries"
	return c
}

func (c Config) Validate() error {
	if c.Port <= 0 {
		return errors.New("Port must be positive")
	}
	return nil
}
