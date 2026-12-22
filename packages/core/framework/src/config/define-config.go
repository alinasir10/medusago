// Package config mirrors @medusajs/framework/src/config.
package config

import (
	"os"

	typesmodulessdk "github.com/hitkey-io/medusago/packages/core/types/src/modules-sdk"
	modulessdk "github.com/hitkey-io/medusago/packages/core/utils/src/modules-sdk"
)

// AuthVerificationConfig is an entry of authVerificationsPerActor.
type AuthVerificationConfig struct {
	EntityType   string `json:"entity_type" yaml:"entity_type"`
	AuthProvider string `json:"auth_provider" yaml:"auth_provider"`
}

// HttpConfig mirrors projectConfig.http.
type HttpConfig struct {
	StoreCors    string `json:"storeCors" yaml:"storeCors"`
	AdminCors    string `json:"adminCors" yaml:"adminCors"`
	AuthCors     string `json:"authCors" yaml:"authCors"`
	JwtSecret    string `json:"jwtSecret" yaml:"jwtSecret"`
	CookieSecret string `json:"cookieSecret" yaml:"cookieSecret"`
	// JwtExpiresIn is a jsonwebtoken/ms duration ("1d", "10h", "60s") or a
	// number of seconds.
	JwtExpiresIn        string `json:"jwtExpiresIn" yaml:"jwtExpiresIn"`
	StoreRelationsLimit int    `json:"storeRelationsLimit" yaml:"storeRelationsLimit"`
	// AuthMethodsPerActor lists the auth providers allowed per actor type.
	AuthMethodsPerActor map[string][]string `json:"authMethodsPerActor" yaml:"authMethodsPerActor"`
	// AuthVerificationsPerActor lists, per actor type, the auth providers
	// whose entity (such as an email) must be verified before an actor token
	// is issued.
	AuthVerificationsPerActor map[string][]AuthVerificationConfig `json:"authVerificationsPerActor" yaml:"authVerificationsPerActor"`
	// RequireActorAssociation, per auth provider.
	RequireActorAssociation map[string]bool `json:"requireActorAssociation" yaml:"requireActorAssociation"`
	RestrictedFields        struct {
		Store []string `json:"store" yaml:"store"`
	} `json:"restrictedFields" yaml:"restrictedFields"`
	// CorsOptions mirrors http.corsOptions: additional CORS options of the
	// /admin, /store and /auth routes.
	CorsOptions *HttpCorsOptions `json:"corsOptions,omitempty" yaml:"corsOptions,omitempty"`
	// SecurityHeaders mirrors http.securityHeaders.
	SecurityHeaders *HttpSecurityHeadersOptions `json:"securityHeaders,omitempty" yaml:"securityHeaders,omitempty"`
}

// HttpSecurityHeadersOptions mirrors HttpSecurityHeadersOptions: the
// security headers set on every response.
type HttpSecurityHeadersOptions struct {
	// Enabled defaults to true.
	Enabled *bool `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	// FrameAncestors defaults to ["'self'"]; when set, X-Frame-Options is
	// not sent.
	FrameAncestors []string `json:"frameAncestors,omitempty" yaml:"frameAncestors,omitempty"`
}

// HttpCorsOptions mirrors HttpCorsOptions. ExposedHeaders, AllowedHeaders
// and Methods are a string or a list of strings.
type HttpCorsOptions struct {
	MaxAge         *float64 `json:"maxAge,omitempty" yaml:"maxAge,omitempty"`
	ExposedHeaders any      `json:"exposedHeaders,omitempty" yaml:"exposedHeaders,omitempty"`
	AllowedHeaders any      `json:"allowedHeaders,omitempty" yaml:"allowedHeaders,omitempty"`
	Methods        any      `json:"methods,omitempty" yaml:"methods,omitempty"`
}

// SessionOptions mirrors projectConfig.sessionOptions.
type SessionOptions struct {
	Name              string `json:"name" yaml:"name"`
	Resave            *bool  `json:"resave" yaml:"resave"`
	Rolling           *bool  `json:"rolling" yaml:"rolling"`
	SaveUninitialized *bool  `json:"saveUninitialized" yaml:"saveUninitialized"`
	Secret            string `json:"secret" yaml:"secret"`
	// Ttl is the session cookie maxAge in milliseconds.
	Ttl *int64 `json:"ttl" yaml:"ttl"`
	// DynamodbOptions selects the DynamoDB session store (connect-dynamodb
	// options: table, prefix, hashKey, readCapacityUnits, writeCapacityUnits,
	// specialKeys, skipThrowMissingSpecialKeys, reapInterval, initialized,
	// and clientOptions for the DynamoDB client: region, endpoint,
	// credentials).
	DynamodbOptions map[string]any `json:"dynamodbOptions,omitempty" yaml:"dynamodbOptions,omitempty"`
}

// CookieOptions mirrors projectConfig.cookieOptions (express-session cookie
// options, spread over the defaults).
type CookieOptions struct {
	Secure   *bool  `json:"secure" yaml:"secure"`
	SameSite any    `json:"sameSite" yaml:"sameSite"`
	Domain   string `json:"domain" yaml:"domain"`
	Path     string `json:"path" yaml:"path"`
	HttpOnly *bool  `json:"httpOnly" yaml:"httpOnly"`
	MaxAge   *int64 `json:"maxAge" yaml:"maxAge"`
	// Partitioned and Priority are passed through to cookie.serialize.
	Partitioned *bool  `json:"partitioned" yaml:"partitioned"`
	Priority    string `json:"priority" yaml:"priority"`
}

// ProjectConfig mirrors projectConfig from medusa-config.
type ProjectConfig struct {
	DatabaseURL string     `json:"databaseUrl" yaml:"databaseUrl"`
	RedisURL    string     `json:"redisUrl" yaml:"redisUrl"`
	HTTP        HttpConfig `json:"http" yaml:"http"`
	// RedisPrefix prefixes the Redis keys (sessions: <prefix>sess:<sid>).
	RedisPrefix string `json:"redisPrefix" yaml:"redisPrefix"`
	// RedisOptions are the node-redis client options of the session store
	// client (createClient({ ...redisOptions, url: redisUrl }); the URL is
	// always redisUrl): name, username, password, database, readonly, RESP,
	// disableClientInfo, socket.{host, port, path, tls, servername,
	// rejectUnauthorized, ca, cert, key, connectTimeout, keepAlive,
	// keepAliveInitialDelay, noDelay, family} and commandOptions.timeout
	// (defineConfig default 60000 ms). The Redis modules keep their own
	// ioredis options.
	RedisOptions   map[string]any  `json:"redisOptions" yaml:"redisOptions"`
	SessionOptions *SessionOptions `json:"sessionOptions" yaml:"sessionOptions"`
	CookieOptions  *CookieOptions  `json:"cookieOptions" yaml:"cookieOptions"`
}

// ModuleProviderConfig is a provider registered on a module.
type ModuleProviderConfig struct {
	Resolve string         `json:"resolve" yaml:"resolve"`
	ID      string         `json:"id" yaml:"id"`
	Options map[string]any `json:"options,omitempty" yaml:"options,omitempty"`
	// IsDefault mirrors is_default (the default provider of the module).
	IsDefault bool `json:"is_default,omitempty" yaml:"is_default,omitempty"`
}

// ModuleConfig is one entry of the resolved modules list.
type ModuleConfig struct {
	Key       string                 `json:"key" yaml:"key"`
	Resolve   string                 `json:"resolve" yaml:"resolve"`
	Disable   bool                   `json:"disable,omitempty" yaml:"disable,omitempty"`
	Providers []ModuleProviderConfig `json:"providers,omitempty" yaml:"providers,omitempty"`
	// Options are the module options besides its providers (e.g. ttl,
	// redisUrl).
	Options map[string]any `json:"options,omitempty" yaml:"options,omitempty"`
	// Module is the definition of a module of the project (what `resolve`
	// points to upstream, e.g. "./src/modules/brand"). Without a Key, the
	// module key is its joiner config service name.
	Module *typesmodulessdk.ModuleExports `json:"-" yaml:"-"`
}

// InputConfig is what a project passes to DefineConfig.
type InputConfig struct {
	ProjectConfig ProjectConfig  `json:"projectConfig" yaml:"projectConfig"`
	Modules       []ModuleConfig `json:"modules,omitempty" yaml:"modules,omitempty"`
	// FeatureFlags mirrors config.featureFlags.
	FeatureFlags map[string]any `json:"featureFlags,omitempty" yaml:"featureFlags,omitempty"`
	// Plugins mirrors config.plugins.
	Plugins []PluginConfig `json:"plugins,omitempty" yaml:"plugins,omitempty"`
	// Admin mirrors config.admin (the admin dashboard options).
	Admin AdminInput `json:"admin,omitempty" yaml:"admin,omitempty"`
}

// AdminInput mirrors the user admin options (AdminOptions). Unset fields
// take the defaults of normalizeAdminConfig.
type AdminInput struct {
	// Disable stops the server from serving the admin dashboard.
	Disable *bool `json:"disable,omitempty" yaml:"disable,omitempty"`
	// Path is where the dashboard is served (default "/app").
	Path *string `json:"path,omitempty" yaml:"path,omitempty"`
	// BackendURL is the URL the dashboard sends API requests to
	// (default MEDUSA_BACKEND_URL or "/").
	BackendURL *string `json:"backendUrl,omitempty" yaml:"backendUrl,omitempty"`
	// StorefrontURL is used by the dashboard for storefront links.
	StorefrontURL *string `json:"storefrontUrl,omitempty" yaml:"storefrontUrl,omitempty"`
	// OutDir is accepted for compatibility; like upstream, the server and the
	// build always use <root>/public/admin (or .medusa/admin for --admin-only).
	OutDir *string `json:"outDir,omitempty" yaml:"outDir,omitempty"`
	// MaxUploadFileSize is the upload limit of the dashboard in bytes
	// (default 1 MiB; math.Inf(1) for no limit).
	MaxUploadFileSize *float64 `json:"maxUploadFileSize,omitempty" yaml:"maxUploadFileSize,omitempty"`
}

// AdminOptions is the resolved config.admin.
type AdminOptions struct {
	Disable           bool
	Path              string
	BackendURL        string
	StorefrontURL     string
	OutDir            string
	MaxUploadFileSize float64
}

// ConfigModule is the resolved configuration.
type ConfigModule struct {
	ProjectConfig ProjectConfig
	Modules       []ModuleConfig
	FeatureFlags  map[string]any
	Plugins       []PluginConfig
	Admin         AdminOptions
}

// defaultAdminURL mirrors DEFAULT_ADMIN_URL.
const defaultAdminURL = "/"

// normalizeAdminConfig mirrors normalizeAdminConfig: the defaults shallow
// merged with the user options.
func normalizeAdminConfig(in AdminInput) AdminOptions {
	out := AdminOptions{
		BackendURL:        envOr("MEDUSA_BACKEND_URL", defaultAdminURL),
		Path:              "/app",
		MaxUploadFileSize: 1024 * 1024,
	}
	if in.Disable != nil {
		out.Disable = *in.Disable
	}
	if in.Path != nil {
		out.Path = *in.Path
	}
	if in.BackendURL != nil {
		out.BackendURL = *in.BackendURL
	}
	if in.StorefrontURL != nil {
		out.StorefrontURL = *in.StorefrontURL
	}
	if in.OutDir != nil {
		out.OutDir = *in.OutDir
	}
	if in.MaxUploadFileSize != nil {
		out.MaxUploadFileSize = *in.MaxUploadFileSize
	}
	return out
}

const medusaCloudExecutionContext = "medusa-cloud"

// DefineConfig mirrors defineConfig from define-config.ts: it fills project
// defaults and merges the user modules over the default modules, keeping the
// upstream order.
func DefineConfig(input InputConfig) ConfigModule {
	pc := input.ProjectConfig
	if pc.DatabaseURL == "" {
		pc.DatabaseURL = os.Getenv("DATABASE_URL")
	}
	// REDIS_URL is only a projectConfig default on Medusa Cloud.
	if pc.RedisURL == "" && os.Getenv("EXECUTION_CONTEXT") == medusaCloudExecutionContext {
		pc.RedisURL = os.Getenv("REDIS_URL")
	}
	if pc.HTTP.JwtSecret == "" {
		pc.HTTP.JwtSecret = resolveEnvSecret("JWT_SECRET")
	}
	if pc.HTTP.CookieSecret == "" {
		pc.HTTP.CookieSecret = resolveEnvSecret("COOKIE_SECRET")
	}
	if pc.HTTP.StoreCors == "" {
		pc.HTTP.StoreCors = envOr("STORE_CORS", defaultStoreCors)
	}
	if pc.HTTP.AdminCors == "" {
		pc.HTTP.AdminCors = envOr("ADMIN_CORS", defaultAdminCors)
	}
	if pc.HTTP.AuthCors == "" {
		pc.HTTP.AuthCors = envOr("AUTH_CORS", defaultAdminCors)
	}
	if pc.HTTP.JwtExpiresIn == "" {
		pc.HTTP.JwtExpiresIn = "1d"
	}
	if pc.HTTP.StoreRelationsLimit == 0 {
		pc.HTTP.StoreRelationsLimit = 3
	}
	if pc.HTTP.RestrictedFields.Store == nil {
		pc.HTTP.RestrictedFields.Store = DefaultStoreRestrictedFields
	}
	if pc.HTTP.AuthMethodsPerActor == nil {
		pc.HTTP.AuthMethodsPerActor = map[string][]string{}
	}
	if pc.HTTP.AuthMethodsPerActor["user"] == nil {
		pc.HTTP.AuthMethodsPerActor["user"] = []string{"emailpass"}
	}
	pc.RedisOptions = normalizeRedisOptions(pc.RedisOptions)

	modules := defaultModules(input.FeatureFlags)
	for _, um := range input.Modules {
		if um.Key == "" && um.Module != nil && um.Module.JoinerConfig != nil {
			um.Key = um.Module.JoinerConfig.ServiceName
		}
		// getKnownModuleName: the key, else the key of a known package
		if um.Key == "" {
			um.Key = modulessdk.ReversedModulePackageName(um.Resolve)
			if um.Key == "" {
				um.Key = ModuleKeyFromResolve(um.Resolve)
			}
		}
		replaced := false
		for i := range modules {
			if modules[i].Key == um.Key {
				modules[i] = um
				replaced = true
				break
			}
		}
		if !replaced {
			modules = append(modules, um)
		}
	}

	return ConfigModule{
		ProjectConfig: pc,
		Modules:       modules,
		FeatureFlags:  input.FeatureFlags,
		Plugins:       resolvePlugins(input.Plugins),
		Admin:         normalizeAdminConfig(input.Admin),
	}
}

// PluginConfig mirrors a resolved plugin entry { resolve, options }.
type PluginConfig struct {
	Resolve string         `json:"resolve" yaml:"resolve"`
	Options map[string]any `json:"options,omitempty" yaml:"options,omitempty"`
}

// resolvePlugins mirrors resolvePlugins: the default @medusajs/draft-order
// plugin, then the configured plugins (by resolve, the last one wins).
func resolvePlugins(configPlugins []PluginConfig) []PluginConfig {
	out := []PluginConfig{{Resolve: "@medusajs/draft-order", Options: map[string]any{}}}
	for _, p := range configPlugins {
		if p.Options == nil {
			p.Options = map[string]any{}
		}
		replaced := false
		for i := range out {
			if out[i].Resolve == p.Resolve {
				out[i] = p
				replaced = true
			}
		}
		if !replaced {
			out = append(out, p)
		}
	}
	return out
}

const (
	defaultStoreCors = "http://localhost:8000"
	defaultAdminCors = "http://localhost:7000,http://localhost:7001,http://localhost:5173"
)

// defaultSecret mirrors DEFAULT_SECRET of define-config.ts.
const defaultSecret = "supersecret"

// resolveEnvSecret mirrors resolveEnvSecret: the secret of an environment
// variable. In production there is never a fallback to the publicly known
// default (it would allow forging tokens): the value stays empty and
// Validate reports it. Outside production the default is used.
func resolveEnvSecret(key string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	if IsProduction() {
		return ""
	}
	return defaultSecret
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func mod(key string, providers ...ModuleProviderConfig) ModuleConfig {
	return ModuleConfig{Key: key, Resolve: modulessdk.MODULE_PACKAGE_NAMES[key], Providers: providers}
}

// defaultModules mirrors the self-hosted default modules of define-config.ts.
func defaultModules(featureFlags map[string]any) []ModuleConfig {
	return []ModuleConfig{
		mod(modulessdk.STOCK_LOCATION),
		mod(modulessdk.INVENTORY),
		mod(modulessdk.PRODUCT),
		mod(modulessdk.PRICING),
		mod(modulessdk.PROMOTION),
		mod(modulessdk.CUSTOMER),
		mod(modulessdk.SALES_CHANNEL),
		mod(modulessdk.CART),
		mod(modulessdk.REGION),
		mod(modulessdk.API_KEY),
		mod(modulessdk.STORE),
		mod(modulessdk.TAX),
		mod(modulessdk.CURRENCY),
		mod(modulessdk.PAYMENT),
		mod(modulessdk.ORDER),
		mod(modulessdk.SETTINGS),
		mod(modulessdk.TRANSLATION),
		mod(modulessdk.AUTH, ModuleProviderConfig{Resolve: "@medusajs/medusa/auth-emailpass", ID: "emailpass"}),
		mod(modulessdk.USER),
		mod(modulessdk.FULFILLMENT, ModuleProviderConfig{Resolve: "@medusajs/medusa/fulfillment-manual", ID: "manual"}),
		mod(modulessdk.NOTIFICATION, ModuleProviderConfig{
			Resolve: "@medusajs/medusa/notification-local",
			ID:      "local",
			Options: map[string]any{"name": "Local Notification Provider", "channels": []string{"feed"}},
		}),
		mod(modulessdk.SEARCH, ModuleProviderConfig{
			Resolve: "@medusajs/medusa/search-postgres",
			ID:      "postgres",
			Options: map[string]any{"engine": "native"},
		}),
		mod(modulessdk.CACHING),
		mod(modulessdk.EVENT_BUS),
		mod(modulessdk.WORKFLOW_ENGINE),
		mod(modulessdk.LOCKING),
		mod(modulessdk.FILE, ModuleProviderConfig{
			Resolve: "@medusajs/medusa/file-local",
			ID:      "local",
		}),
	}
}

// normalizeRedisOptions mirrors the redisOptions of normalizeProjectConfig:
// the user options with socket (whose reconnectStrategy, a function, is the
// go-redis retry backoff of the client) and commandOptions.timeout 60000 ms
// unless set.
func normalizeRedisOptions(in map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range in {
		out[k] = v
	}
	socket := map[string]any{}
	if s, ok := in["socket"].(map[string]any); ok {
		for k, v := range s {
			socket[k] = v
		}
	}
	out["socket"] = socket
	commandOptions := map[string]any{"timeout": float64(60 * 1000)}
	if c, ok := in["commandOptions"].(map[string]any); ok {
		for k, v := range c {
			commandOptions[k] = v
		}
	}
	out["commandOptions"] = commandOptions
	return out
}

// DefaultStoreRestrictedFields mirrors DEFAULT_STORE_RESTRICTED_FIELDS.
var DefaultStoreRestrictedFields = []string{"order", "orders"}

// IsProduction mirrors isProduction: NODE_ENV=production.
func IsProduction() bool { return os.Getenv("NODE_ENV") == "production" }

// IsStaging mirrors the NODE_ENV=staging check of the express loader.
func IsStaging() bool { return os.Getenv("NODE_ENV") == "staging" }
