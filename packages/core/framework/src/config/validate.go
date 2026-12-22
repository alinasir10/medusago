package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
)

// Validate mirrors the http part of ConfigManager.buildHttpConfig: a missing
// http.jwtSecret or http.cookieSecret is an error in production and a warning
// elsewhere (where defineConfig has already filled the default, so the
// warning only shows for configurations built without it).
func Validate(cfg ConfigModule, logger *slog.Logger) error {
	http := cfg.ProjectConfig.HTTP
	for _, m := range []struct{ name, value string }{
		{"http.jwtSecret", http.JwtSecret},
		{"http.cookieSecret", http.CookieSecret},
	} {
		if m.value != "" {
			continue
		}
		if IsProduction() {
			return fmt.Errorf("[config] ⚠️ %s not found.", m.name)
		}
		if logger != nil {
			logger.Warn(m.name + " not found. Using default 'supersecret'.")
		}
	}
	return nil
}

// pgConnectionEnvVars are the PostgreSQL environment variables a connection
// can be configured with instead of a database URL.
var pgConnectionEnvVars = []string{"PGHOST", "PGHOSTADDR", "PGPORT", "PGDATABASE", "PGUSER", "PGSERVICE"}

// ValidateDatabaseURL mirrors the check of pgConnectionLoader: without a
// database URL or a PostgreSQL environment variable the start fails instead
// of connecting to the local default database.
func ValidateDatabaseURL(cfg ConfigModule) error {
	if cfg.ProjectConfig.DatabaseURL != "" {
		return nil
	}
	for _, k := range pgConnectionEnvVars {
		if os.Getenv(k) != "" {
			return nil
		}
	}
	return errors.New(`The database URL isn't set. Set the "DATABASE_URL" environment variable, the "projectConfig.databaseUrl" option in medusa-config, or the PostgreSQL connection environment variables (for example, "PGHOST" and "PGDATABASE").`)
}
