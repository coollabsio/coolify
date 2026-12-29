package remote

import (
	"math"
	"path/filepath"
	"time"

	"app/internal/config"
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
	settings := config.Get()
	storage, ssh := settings.Paths.Storage, settings.SSH
	if absolute, err := filepath.Abs(storage); err == nil {
		storage = absolute
	}
	return Config{
		StorageDir:            storage,
		MuxEnabled:            ssh.MuxEnabled,
		MuxPersistTime:        ssh.MuxPersistTime,
		MuxHealthCheckEnabled: ssh.MuxHealthCheckEnabled,
		MuxHealthCheckTimeout: ssh.MuxHealthCheckTimeout,
		MuxLockTTL:            ssh.MuxLockTTL,
		MuxLockTimeout:        ssh.MuxLockTimeout,
		MuxOrphanMinAge:       ssh.MuxOrphanMinAge,
		MuxOrphanReap:         ssh.MuxOrphanReap,
		ConnectionTimeout:     10,
		ServerInterval:        20,
		CommandTimeout:        ssh.CommandTimeout,
		MaxRetries:            ssh.MaxRetries,
		HandshakeMaxRetries:   ssh.HandshakeMaxRetries,
		RetryBaseDelay:        ssh.RetryBaseDelay,
		RetryMaxDelay:         ssh.RetryMaxDelay,
		RetryMultiplier:       ssh.RetryMultiplier,
		HostKeyChecking:       ssh.HostKeyChecking,
	}
}

// RetryDelay is calculateRetryDelay(): whole seconds. The first attempt is 0.
func (c Config) RetryDelay(attempt int) time.Duration {
	delay := math.Min(c.RetryBaseDelay*math.Pow(c.RetryMultiplier, float64(attempt)), c.RetryMaxDelay)
	return time.Duration(int64(delay)) * time.Second
}
