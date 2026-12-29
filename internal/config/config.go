package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server         ServerConfig   `yaml:"server"`
	Redis          RedisConfig    `yaml:"redis"`
	Postgres       PostgresConfig `yaml:"postgres"`
	JWT            JWTConfig      `yaml:"jwt"`
	Vault          VaultConfig    `yaml:"vault"`
	Site           SiteConfig     `yaml:"site"`
	AllowedOrigins []string       `yaml:"cors_allowed_origins"`
}

type ServerConfig struct {
	Host  string `yaml:"host"`
	Port  int    `yaml:"port"`
	Debug bool   `yaml:"debug"`
}

type PostgresConfig struct {
	Host         string `yaml:"host"`
	Port         int    `yaml:"port"`
	User         string `yaml:"user"`
	Password     string `yaml:"password"`
	DBName       string `yaml:"dbname"`
	SSLMode      string `yaml:"sslmode"`
	MaxIdleConns int    `yaml:"max_idle_conns"`
	MaxOpenConns int    `yaml:"max_open_conns"`
}

type JWTConfig struct {
	AccessSecret      string `yaml:"access_secret"`
	AccessExpireHours int    `yaml:"access_expire_hours"`
}

type VaultConfig struct {
	MasterKey string `yaml:"master_key"`
}

type RedisConfig struct {
	Addr     string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
}

type SiteConfig struct {
	Name        string `yaml:"name"`
	BrandFA     string `yaml:"brand_fa"`
	Domain      string `yaml:"domain"`
	Currency    string `yaml:"currency"`
	SupportText string `yaml:"support_text"`
}

// loadSecretsFile merges KEY=VALUE pairs from ANAHIX_SECRETS_FILE (default
// etc/secrets.env) into the environment when the variable is not already set.
func loadSecretsFile() {
	path := strings.TrimSpace(os.Getenv("ANAHIX_SECRETS_FILE"))
	if path == "" {
		path = "etc/secrets.env"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.Index(line, "=")
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		val = strings.Trim(val, "\"'")
		if key != "" && os.Getenv(key) == "" {
			_ = os.Setenv(key, val)
		}
	}
}

func LoadConfig(path string) (*Config, error) {
	loadSecretsFile()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	// Environment variable overrides
	if env := strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV"))); env == "production" || env == "prod" {
		cfg.Server.Debug = false
	}
	if host := strings.TrimSpace(os.Getenv("SERVER_HOST")); host != "" {
		cfg.Server.Host = host
	}
	if port := strings.TrimSpace(os.Getenv("SERVER_PORT")); port != "" {
		if p, err := strconv.Atoi(port); err == nil && p > 0 {
			cfg.Server.Port = p
		}
	}
	if host := os.Getenv("POSTGRES_HOST"); host != "" {
		cfg.Postgres.Host = host
	}
	if port := os.Getenv("POSTGRES_PORT"); port != "" {
		if p, err := strconv.Atoi(port); err == nil && p > 0 {
			cfg.Postgres.Port = p
		}
	}
	if user := os.Getenv("POSTGRES_USER"); user != "" {
		cfg.Postgres.User = user
	}
	if pass := os.Getenv("POSTGRES_PASSWORD"); pass != "" {
		cfg.Postgres.Password = pass
	}
	if db := os.Getenv("POSTGRES_DB"); db != "" {
		cfg.Postgres.DBName = db
	}
	if sslMode := os.Getenv("POSTGRES_SSLMODE"); sslMode != "" {
		cfg.Postgres.SSLMode = sslMode
	}
	if key := os.Getenv("VAULT_MASTER_KEY"); key != "" {
		cfg.Vault.MasterKey = key
	}
	if jwtSecret := os.Getenv("JWT_ACCESS_SECRET"); jwtSecret != "" {
		cfg.JWT.AccessSecret = jwtSecret
	}
	if redisAddr := strings.TrimSpace(os.Getenv("REDIS_ADDR")); redisAddr != "" {
		cfg.Redis.Addr = redisAddr
	}
	if redisPass := os.Getenv("REDIS_PASSWORD"); redisPass != "" {
		cfg.Redis.Password = redisPass
	}
	if redisDB := strings.TrimSpace(os.Getenv("REDIS_DB")); redisDB != "" {
		if dbNum, err := strconv.Atoi(redisDB); err == nil && dbNum >= 0 {
			cfg.Redis.DB = dbNum
		}
	}
	if domain := strings.TrimSpace(os.Getenv("SITE_DOMAIN")); domain != "" {
		cfg.Site.Domain = domain
	}
	if origins := os.Getenv("CORS_ALLOWED_ORIGINS"); origins != "" {
		var list []string
		for _, o := range strings.Split(origins, ",") {
			if trimmed := strings.TrimSpace(o); trimmed != "" {
				list = append(list, trimmed)
			}
		}
		cfg.AllowedOrigins = list
	}
	if env := strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV"))); (env == "production" || env == "prod") && strings.TrimSpace(os.Getenv("CORS_ALLOWED_ORIGINS")) == "" {
		filtered := make([]string, 0, len(cfg.AllowedOrigins))
		for _, origin := range cfg.AllowedOrigins {
			l := strings.ToLower(origin)
			if strings.Contains(l, "localhost") || strings.Contains(l, "127.0.0.1") {
				continue
			}
			filtered = append(filtered, origin)
		}
		cfg.AllowedOrigins = filtered
	}
	if len(cfg.AllowedOrigins) == 0 && cfg.Site.Domain != "" {
		domain := strings.TrimRight(strings.TrimSpace(cfg.Site.Domain), "/")
		cfg.AllowedOrigins = []string{domain}
		if strings.Contains(domain, "://") {
			parts := strings.SplitN(domain, "://", 2)
			if strings.HasPrefix(parts[1], "www.") {
				cfg.AllowedOrigins = append(cfg.AllowedOrigins, parts[0]+"://"+strings.TrimPrefix(parts[1], "www."))
			} else {
				cfg.AllowedOrigins = append(cfg.AllowedOrigins, parts[0]+"://www."+parts[1])
			}
		}
	}

	return &cfg, nil
}

// ValidateForProduction rejects insecure default secrets and missing
// production-critical configuration. It is a no-op in debug/dev mode.
func (c *Config) ValidateForProduction() error {
	if c.Server.Debug {
		return nil
	}
	var problems []string

	jwtSecret := strings.TrimSpace(c.JWT.AccessSecret)
	if len(jwtSecret) < 32 || strings.Contains(strings.ToLower(jwtSecret), "change-in-prod") ||
		jwtSecret == "anahix-super-secure-jwt-secret-key-2026" {
		problems = append(problems, "JWT_ACCESS_SECRET must be a unique secret of at least 32 characters")
	}

	vaultKey := strings.TrimSpace(c.Vault.MasterKey)
	if len(vaultKey) < 32 || strings.Contains(strings.ToLower(vaultKey), "change-in-prod") {
		problems = append(problems, "VAULT_MASTER_KEY must be a unique secret of at least 32 characters")
	}

	if strings.TrimSpace(c.Postgres.Password) == "" || c.Postgres.Password == "postgrespassword" || strings.TrimSpace(c.Postgres.Password) == "anahix_db_pass" {
		problems = append(problems, "POSTGRES_PASSWORD must not use the default development password")
	}
	if strings.TrimSpace(c.Site.Domain) == "" || !strings.HasPrefix(c.Site.Domain, "http") {
		problems = append(problems, "SITE_DOMAIN must be an absolute URL (e.g. https://anahix.ir)")
	}
	if len(problems) > 0 {
		return fmt.Errorf("insecure production configuration: %s", strings.Join(problems, "; "))
	}
	return nil
}
