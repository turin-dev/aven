// Package platform defines Aven's runtime settings and paths.
package platform

import (
	"os"
	"path/filepath"
	"runtime"
)

const (
	envPrefix    = "AVEN_"
	Prefix       = "aven"
	DNSSuffix    = "aven.internal"
	DataDir      = "/var/lib/aven"
	DBName       = "aven.db"
	EnvFile      = "/etc/aven/aven.env"
	AgentDataDir = "/var/lib/aven-agent"
)

// EnvFrom reads AVEN_<suffix> using getenv, or the process environment when getenv is nil.
func EnvFrom(getenv func(string) string, suffix string) string {
	if getenv == nil {
		getenv = os.Getenv
	}
	return getenv(envPrefix + suffix)
}

func Env(suffix string) string { return os.Getenv(envPrefix + suffix) }

func EnvDefault(suffix, def string) string {
	if v := Env(suffix); v != "" {
		return v
	}
	return def
}

func DefaultDataDir() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(programDataDir(), "Aven", "data")
	}
	return DataDir
}

func DBPath(dataDir string) string { return filepath.Join(dataDir, DBName) }

func DefaultEnvFile() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(programDataDir(), "Aven", "aven.env")
	}
	return EnvFile
}

func programDataDir() string {
	if dir := os.Getenv("ProgramData"); dir != "" {
		return dir
	}
	return `C:\ProgramData`
}

func PrivateHost(label, env string) string { return label + "." + env + "." + DNSSuffix }
