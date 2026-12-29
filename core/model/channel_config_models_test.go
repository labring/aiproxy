//nolint:testpackage
package model

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/labring/aiproxy/core/common/config"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

// useConfigFile points the configuration loader at a file for the test.
func useConfigFile(t *testing.T, content string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(
		t,
		os.WriteFile(path, []byte(content), 0o600), //nolint:gosec // test input in a temp file
	)

	previousPath, previousDisabled := config.ConfigFilePath, config.DisableModelConfig
	config.ConfigFilePath = path
	config.DisableModelConfig = false

	reloadYAMLConfig()

	t.Cleanup(func() {
		config.ConfigFilePath, config.DisableModelConfig = previousPath, previousDisabled

		reloadYAMLConfig()
	})
}

func reloadYAMLConfig() {
	yamlConfigCacheMutex.Lock()
	yamlConfigCache, yamlConfigCacheTime = nil, time.Time{}
	yamlConfigCacheMutex.Unlock()
}

// A model declared in the modelconfigs of the configuration file has a model
// config, so a channel keeps it without a row in the database.
func TestChannelKeepsModelsDeclaredInConfigFile(t *testing.T) {
	db, err := OpenSQLite(filepath.Join(t.TempDir(), "config_models.db"))
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&ModelConfig{}))

	previousDB := DB
	DB = db

	t.Cleanup(func() {
		DB = previousDB
		sqlDB, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, sqlDB.Close())
	})

	require.NoError(
		t,
		db.Create(&ModelConfig{Model: "in-database", Type: mode.ChatCompletions}).Error,
	)

	useConfigFile(t, "modelconfigs:\n  - model: in-config\n    type_name: chat\n")

	channel := &Channel{
		Type:   ChannelTypeOpenAI,
		Models: []string{"in-database", "in-config", "unknown"},
	}
	initializeChannelModels(channel)
	require.Equal(t, []string{"in-config", "in-database"}, channel.Models)

	found, missing, err := GetModelConfigWithModels([]string{"in-database", "in-config", "unknown"})
	require.NoError(t, err)
	require.Equal(t, []string{"unknown"}, missing)
	require.Equal(t, []string{"in-database", "in-config"}, found)

	require.EqualError(
		t,
		CheckModelConfigExist([]string{"in-config", "unknown"}),
		"model config not found: [unknown]",
	)
	require.NoError(t, CheckModelConfigExist([]string{"in-config"}))
}
