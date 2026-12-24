package remote

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config has the values of constants.ssh in config/constants.php.
type Config struct {
	// StorageDir is storage_path() of the PHP application. Go shares app/ssh with PHP.
	StorageDir string

	MuxEnabled            bool
	MuxPersistTime        string
	MuxHealthCheckEnabled bool
	MuxHealthCheckTimeout int
	MuxLockTTL            int
	MuxLockTimeout        int
	MuxOrphanMinAge       int
	MuxOrphanReap         bool
	ConnectionTimeout     int
	ServerInterval        int
	CommandTimeout        int
	MaxRetries            int
	HandshakeMaxRetries   int
	RetryBaseDelay        float64
	RetryMaxDelay         float64
	RetryMultiplier       float64
	HostKeyChecking       string
}

// ConfigFromEnv reads the variables that config/constants.php reads. COOLIFY_STORAGE_PATH
// overrides the storage directory, which is COOLIFY_ROOT/storage by default.
func ConfigFromEnv() Config {
	storage := os.Getenv("COOLIFY_STORAGE_PATH")
	if storage == "" {
		root := os.Getenv("COOLIFY_ROOT")
		if root == "" {
			root = ".."
		}
		storage = filepath.Join(root, "storage")
	}
	if absolute, err := filepath.Abs(storage); err == nil {
		storage = absolute
	}
	c := Config{
		StorageDir:            storage,
		MuxEnabled:            envBool("MUX_ENABLED", envBool("SSH_MUX_ENABLED", true)),
		MuxPersistTime:        env("SSH_MUX_PERSIST_TIME", "3600"),
		MuxHealthCheckEnabled: envBool("SSH_MUX_HEALTH_CHECK_ENABLED", true),
		MuxHealthCheckTimeout: envInt("SSH_MUX_HEALTH_CHECK_TIMEOUT", 5),
		MuxLockTTL:            envInt("SSH_MUX_LOCK_TTL", 30),
		MuxLockTimeout:        envInt("SSH_MUX_LOCK_TIMEOUT", 10),
		MuxOrphanMinAge:       envInt("SSH_MUX_ORPHAN_MIN_AGE", 600),
		MuxOrphanReap:         envBool("SSH_MUX_ORPHAN_REAP_ENABLED", false),
		ConnectionTimeout:     10,
		ServerInterval:        20,
		CommandTimeout:        envInt("SSH_COMMAND_TIMEOUT", 3600),
		MaxRetries:            envInt("SSH_MAX_RETRIES", 3),
		HandshakeMaxRetries:   envInt("SSH_HANDSHAKE_MAX_RETRIES", 5),
		RetryBaseDelay:        envFloat("SSH_RETRY_BASE_DELAY", 2),
		RetryMaxDelay:         envFloat("SSH_RETRY_MAX_DELAY", 30),
		RetryMultiplier:       envFloat("SSH_RETRY_MULTIPLIER", 2),
		HostKeyChecking:       strings.ToLower(strings.Trim(env("SSH_HOST_KEY_CHECKING", "warn"), phpSpace)),
	}
	if c.CommandTimeout <= 0 {
		c.CommandTimeout = 3600
	}
	return c
}

// RetryDelay is calculateRetryDelay(): whole seconds. The first attempt is 0.
func (c Config) RetryDelay(attempt int) time.Duration {
	delay := math.Min(c.RetryBaseDelay*math.Pow(c.RetryMultiplier, float64(attempt)), c.RetryMaxDelay)
	return time.Duration(int64(delay)) * time.Second
}

func env(name, fallback string) string {
	if value, ok := os.LookupEnv(name); ok {
		return value
	}
	return fallback
}

func envBool(name string, fallback bool) bool {
	value, ok := os.LookupEnv(name)
	if !ok {
		return fallback
	}
	switch strings.ToLower(value) {
	case "", "0", "false", "(false)", "null", "(null)", "empty", "(empty)":
		return false
	}
	return true
}

func envInt(name string, fallback int) int {
	return int(envFloat(name, float64(fallback)))
}

func envFloat(name string, fallback float64) float64 {
	value, ok := os.LookupEnv(name)
	if !ok {
		return fallback
	}
	number, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil {
		return 0
	}
	return number
}
