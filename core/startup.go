package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/balance"
	"github.com/labring/aiproxy/core/common/config"
	"github.com/labring/aiproxy/core/common/conv"
	"github.com/labring/aiproxy/core/common/notify"
	"github.com/labring/aiproxy/core/common/oncall"
	"github.com/labring/aiproxy/core/common/pprof"
	"github.com/labring/aiproxy/core/middleware"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/router"
	log "github.com/sirupsen/logrus"
)

func initializeServices(pprofPort int) error {
	initializePprof(pprofPort)
	initializeNotifier()

	if err := common.InitRedisClient(); err != nil {
		return err
	}

	// Initialize oncall after Redis so it can use Redis for state synchronization
	oncall.Init()

	if err := initializeBalance(); err != nil {
		return err
	}

	if err := model.InitDB(); err != nil {
		return err
	}

	if err := initializeOptionAndCaches(); err != nil {
		return err
	}

	return model.InitLogDB(int(config.GetCleanLogBatchSize()))
}

func initializePprof(pprofPort int) {
	go func() {
		err := pprof.RunPprofServer(pprofPort)
		if err != nil {
			log.Errorf("run pprof server error: %v", err)
		}
	}()
}

func initializeBalance() error {
	sealosJwtKey := os.Getenv("SEALOS_JWT_KEY")
	if sealosJwtKey == "" {
		log.Info("SEALOS_JWT_KEY is not set, balance will not be enabled")
		return nil
	}

	log.Info("SEALOS_JWT_KEY is set, balance will be enabled")

	return balance.InitSealos(sealosJwtKey, os.Getenv("SEALOS_ACCOUNT_URL"))
}

func initializeNotifier() {
	feishuWh := os.Getenv("NOTIFY_FEISHU_WEBHOOK")
	if feishuWh != "" {
		notify.SetDefaultNotifier(notify.NewFeishuNotify(feishuWh))
		log.Info("NOTIFY_FEISHU_WEBHOOK is set, notifier will be use feishu")
	}
}

func initializeOptionAndCaches() error {
	log.Info("starting init config and channel")

	if err := model.InitOption2DB(); err != nil {
		return err
	}

	return model.InitModelConfigAndChannelCache()
}

func startSyncServices(ctx context.Context, wg *sync.WaitGroup) {
	wg.Add(2)

	go model.SyncOptions(ctx, wg, time.Second*5)
	go model.SyncModelConfigAndChannelCache(ctx, wg, time.Second*10)
}

func setupHTTPServer(listen string) (*http.Server, *gin.Engine) {
	server := gin.New()

	switch {
	case config.TrustedProxies == "*":
		log.Warn(
			"TRUSTED_PROXIES=* trusts forwarding headers from any address, " +
				"so X-Forwarded-For can be spoofed",
		)
	case config.TrustedProxies != "":
		proxies := strings.Split(config.TrustedProxies, ",")
		for i := range proxies {
			proxies[i] = strings.TrimSpace(proxies[i])
		}

		if err := server.SetTrustedProxies(proxies); err != nil {
			panic(fmt.Sprintf("invalid TRUSTED_PROXIES %q: %v", config.TrustedProxies, err))
		}
	default:
		if err := server.SetTrustedProxies(config.DefaultTrustedProxies); err != nil {
			panic(fmt.Sprintf("invalid default trusted proxies: %v", err))
		}

		log.Info(
			"TRUSTED_PROXIES is not set: trusting forwarding headers only from " +
				"loopback and private ranges; set it to the gateway CIDRs for exact control",
		)
	}

	server.Use(
		middleware.GinRecoveryHandler,
		middleware.GuardForwardedHeaders(),
		middleware.NewLog(log.StandardLogger()),
		middleware.RequestIDMiddleware,
		middleware.CORS(),
	)
	router.SetRouter(server)

	listenEnv := os.Getenv("LISTEN")
	if listenEnv != "" {
		listen = listenEnv
	}

	return &http.Server{
		Addr:              listen,
		ReadHeaderTimeout: 10 * time.Second,
		Handler:           server,
	}, server
}

var loadedEnvFiles []string

// loadEnv loads the dotenv files of the working directory; a later file
// overrides the earlier ones and the environment. The ADMIN_KEY that an
// earlier start generated into .env.aiproxy.local is the exception: it counts
// only when the environment, .env and .env.local name no key, so that a
// deployment replaces a generated key by setting its own.
func loadEnv() {
	loadEnvFile(".env")
	loadEnvFile(".env.local")

	adminKey := os.Getenv("ADMIN_KEY")

	loadEnvFile(".env.aiproxy.local")

	if adminKey == "" {
		return
	}

	if err := os.Setenv("ADMIN_KEY", adminKey); err != nil {
		panic("failed to restore ADMIN_KEY: " + err.Error())
	}
}

func loadEnvFile(envfile string) {
	absPath, err := filepath.Abs(envfile)
	if err != nil {
		panic(
			fmt.Sprintf(
				"failed to get absolute path of env file: %s, error: %s",
				envfile,
				err.Error(),
			),
		)
	}

	file, err := os.Stat(absPath)
	if err != nil {
		return
	}

	if file.IsDir() {
		return
	}

	if err := godotenv.Overload(absPath); err != nil {
		panic(fmt.Sprintf("failed to load env file: %s, error: %s", absPath, err.Error()))
	}

	loadedEnvFiles = append(loadedEnvFiles, absPath)
}

func printLoadedEnvFiles() {
	for _, envfile := range loadedEnvFiles {
		log.Infof("loaded env file: %s", envfile)
	}
}

func listenAndServe(srv *http.Server) {
	if err := srv.ListenAndServe(); err != nil &&
		!errors.Is(err, http.ErrServerClosed) {
		log.Fatal("failed to start HTTP server: " + err.Error())
	}
}

const (
	keyChars = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
)

func generateAdminKey() string {
	key := make([]byte, 48)
	for i := range key {
		key[i] = keyChars[rand.IntN(len(keyChars))]
	}

	return conv.BytesToString(key)
}

func writeToEnvFile(envFile, key, value string) error {
	var lines []string
	if content, err := os.ReadFile(envFile); err == nil {
		lines = strings.Split(string(content), "\n")
	}

	keyPrefix := key + "="

	found := false
	for i, line := range lines {
		if strings.HasPrefix(line, keyPrefix) {
			lines[i] = key + "=" + value
			found = true
			break
		}
	}

	if !found {
		lines = append(lines, key+"="+value)
	}

	content := strings.Join(lines, "\n")
	if !strings.HasSuffix(content, "\n") && content != "" {
		content += "\n"
	}

	return os.WriteFile( //nolint:gosec // envFile is an internal config path
		envFile,
		[]byte(content),
		0o600,
	)
}

// exampleAdminKey is the key that docker-compose.yaml set for every
// deployment until it was removed. It is public: a server that still takes it
// accepts anyone as its admin.
const exampleAdminKey = "aiproxy"

func ensureAdminKey() error {
	if config.AdminKey != "" {
		if config.AdminKey == exampleAdminKey {
			log.Warn(
				"ADMIN_KEY is the example value of the documentation and is public: set your own",
			)
		} else {
			log.Info("AdminKey is already set")
		}

		return nil
	}

	log.Info("AdminKey is not set, generating new AdminKey...")

	config.AdminKey = generateAdminKey()

	envFile := ".env.aiproxy.local"

	absEnvFile, err := filepath.Abs(envFile)
	if err == nil {
		envFile = absEnvFile
	}

	if err := writeToEnvFile(envFile, "ADMIN_KEY", config.AdminKey); err != nil {
		return fmt.Errorf("failed to write AdminKey to %s: %w", envFile, err)
	}

	log.Info("Generated new AdminKey and saved to " + envFile)

	return nil
}

// warnAdminAPIAllowlist reports the entries of ADMIN_API_ALLOWED_IPS that were
// left out: an address that cannot call the admin API is then explained.
func warnAdminAPIAllowlist() {
	if len(config.InvalidAdminAPIAllowedIPs) == 0 {
		return
	}

	log.Warn(
		"ADMIN_API_ALLOWED_IPS leaves out what is neither an IP address nor a CIDR range: " +
			strings.Join(config.InvalidAdminAPIAllowedIPs, ", "),
	)
}
