package main

import (
	"errors"
	"fmt"
	"strconv"
)

// config holds the server settings described in specs/operations.md.
type config struct {
	ListenAddr       string
	ControlPlaneURL  string
	MigrateOnStart   bool
	BaseDomain       string
	DefaultWorkspace string
}

func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{
		ListenAddr:       getenv("MB_LISTEN_ADDR"),
		ControlPlaneURL:  getenv("MB_CONTROL_PLANE_URL"),
		MigrateOnStart:   true,
		BaseDomain:       getenv("MB_BASE_DOMAIN"),
		DefaultWorkspace: getenv("MB_DEFAULT_WORKSPACE"),
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = ":8080"
	}
	if cfg.ControlPlaneURL == "" {
		return config{}, errors.New("MB_CONTROL_PLANE_URL is required")
	}
	if v := getenv("MB_MIGRATE_ON_START"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return config{}, fmt.Errorf("MB_MIGRATE_ON_START: %q is not a boolean", v)
		}
		cfg.MigrateOnStart = b
	}
	return cfg, nil
}
