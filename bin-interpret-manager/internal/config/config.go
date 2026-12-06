package config

import (
	"strings"
	"sync"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	globalConfig Config
	once         sync.Once
)

// defaults of the interpretation settings
const (
	DefaultTranslateModel         = "gemini-3.5-flash-lite"
	DefaultMaxSessionsPerCustomer = 20
)

// Config holds all configuration for the interpret-manager service
type Config struct {
	DatabaseDSN             string
	PrometheusEndpoint      string
	PrometheusListenAddress string
	RabbitMQAddress         string
	RedisAddress            string
	RedisPassword           string
	RedisDatabase           int

	GoogleAPIKey           string // translation API key. empty or an unresolved placeholder disables the feature
	TranslateModel         string // translation model name
	MaxSessionsPerCustomer int    // concurrent active sessions allowed per customer
}

// IsTranslateKeyConfigured returns true when the translation key is usable: it is not empty and
// not an unresolved deployment placeholder (for example "[[BIN_MANAGER__GOOGLE_API_KEY]]").
// Without a usable key the interpretation behaves as disabled.
func (c *Config) IsTranslateKeyConfigured() bool {
	key := strings.TrimSpace(c.GoogleAPIKey)
	if key == "" {
		return false
	}
	if strings.HasPrefix(key, "[[") || strings.Contains(key, "]]") {
		return false
	}

	return true
}

// Get returns the current configuration
func Get() *Config {
	return &globalConfig
}

// bindings maps the flag names to the environment variable names.
var bindings = map[string]string{
	"database_dsn":              "DATABASE_DSN",
	"prometheus_endpoint":       "PROMETHEUS_ENDPOINT",
	"prometheus_listen_address": "PROMETHEUS_LISTEN_ADDRESS",
	"rabbitmq_address":          "RABBITMQ_ADDRESS",
	"redis_address":             "REDIS_ADDRESS",
	"redis_password":            "REDIS_PASSWORD",
	"redis_database":            "REDIS_DATABASE",
	"google_api_key":            "GOOGLE_API_KEY",
	"translate_model":           "INTERPRET_TRANSLATE_MODEL",
	"max_sessions_per_customer": "INTERPRET_MAX_SESSIONS_PER_CUSTOMER",
}

func defineFlags(f interface {
	String(name string, value string, usage string) *string
	Int(name string, value int, usage string) *int
}) {
	f.String("database_dsn", "testid:testpassword@tcp(127.0.0.1:3306)/test", "Database connection DSN")
	f.String("prometheus_endpoint", "/metrics", "Prometheus metrics endpoint")
	f.String("prometheus_listen_address", ":2112", "Prometheus listen address")
	f.String("rabbitmq_address", "amqp://guest:guest@localhost:5672", "RabbitMQ server address")
	f.String("redis_address", "127.0.0.1:6379", "Redis server address")
	f.String("redis_password", "", "Redis server password")
	f.Int("redis_database", 1, "Redis database index")
	f.String("google_api_key", "", "API key of the translation provider. Empty disables the interpretation")
	f.String("translate_model", DefaultTranslateModel, "Translation model name")
	f.Int("max_sessions_per_customer", DefaultMaxSessionsPerCustomer, "Concurrent active interpretation sessions allowed per customer")
}

// Bootstrap binds CLI flags and environment variables for configuration.
func Bootstrap(cmd *cobra.Command) error {
	viper.AutomaticEnv()
	f := cmd.PersistentFlags()
	defineFlags(f)

	for flagKey, envKey := range bindings {
		if errBind := viper.BindPFlag(flagKey, f.Lookup(flagKey)); errBind != nil {
			return errors.Wrapf(errBind, "could not bind flag. key: %s", flagKey)
		}

		if errBind := viper.BindEnv(flagKey, envKey); errBind != nil {
			return errors.Wrapf(errBind, "could not bind the env. key: %s", envKey)
		}
	}

	return nil
}

// LoadGlobalConfig loads configuration from viper into the global singleton.
func LoadGlobalConfig() {
	once.Do(load)
}

func load() {
	globalConfig = newConfigFromViper()
}

// newConfigFromViper builds the configuration from viper and replaces an empty model or a
// non positive limit with the default.
func newConfigFromViper() Config {
	res := Config{
		DatabaseDSN:             viper.GetString("database_dsn"),
		PrometheusEndpoint:      viper.GetString("prometheus_endpoint"),
		PrometheusListenAddress: viper.GetString("prometheus_listen_address"),
		RabbitMQAddress:         viper.GetString("rabbitmq_address"),
		RedisAddress:            viper.GetString("redis_address"),
		RedisPassword:           viper.GetString("redis_password"),
		RedisDatabase:           viper.GetInt("redis_database"),

		GoogleAPIKey:           viper.GetString("google_api_key"),
		TranslateModel:         viper.GetString("translate_model"),
		MaxSessionsPerCustomer: viper.GetInt("max_sessions_per_customer"),
	}

	if res.TranslateModel == "" {
		res.TranslateModel = DefaultTranslateModel
	}
	if res.MaxSessionsPerCustomer <= 0 {
		res.MaxSessionsPerCustomer = DefaultMaxSessionsPerCustomer
	}

	return res
}
