package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/common/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

const generatedKey = "generated-by-an-earlier-start"

// chdir starts in an empty directory that holds the given dotenv files.
func chdir(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()
	t.Chdir(dir)

	loadedEnvFiles = nil

	for name, content := range files {
		require.NoError(t, os.WriteFile(
			filepath.Join(dir, name),
			[]byte(content),
			0o600,
		))
	}

	return dir
}

// A deployment that sets ADMIN_KEY replaces the key an earlier start
// generated, without editing the file it was saved to.
func TestLoadEnvKeepsTheAdminKeyOfTheEnvironment(t *testing.T) {
	chdir(t, map[string]string{".env.aiproxy.local": "ADMIN_KEY=" + generatedKey + "\n"})
	t.Setenv("ADMIN_KEY", "set-by-the-deployment")

	loadEnv()

	require.Equal(t, "set-by-the-deployment", os.Getenv("ADMIN_KEY"))
}

// The compose file passes an empty ADMIN_KEY when none is configured, which
// leaves the generated key in place.
func TestLoadEnvTakesTheGeneratedAdminKeyWhenTheEnvironmentHasNone(t *testing.T) {
	chdir(t, map[string]string{".env.aiproxy.local": "ADMIN_KEY=" + generatedKey + "\n"})
	t.Setenv("ADMIN_KEY", "")

	loadEnv()

	require.Equal(t, generatedKey, os.Getenv("ADMIN_KEY"))
}

func TestLoadEnvLetsTheLaterFilesOverrideTheEarlierOnes(t *testing.T) {
	chdir(t, map[string]string{
		".env":       "AIPROXY_TEST_VALUE=from-dot-env\n",
		".env.local": "AIPROXY_TEST_VALUE=from-dot-env-local\n",
	})
	t.Setenv("AIPROXY_TEST_VALUE", "from-the-environment")

	loadEnv()

	require.Equal(t, "from-dot-env-local", os.Getenv("AIPROXY_TEST_VALUE"))
}

// A .env file keeps overriding the environment for ADMIN_KEY as for every
// other variable, and it wins over the generated key as well.
func TestLoadEnvTakesTheAdminKeyOfTheEnvFilesOverTheGeneratedOne(t *testing.T) {
	chdir(t, map[string]string{
		".env":               "ADMIN_KEY=from-dot-env\n",
		".env.aiproxy.local": "ADMIN_KEY=" + generatedKey + "\n",
	})
	t.Setenv("ADMIN_KEY", "from-the-environment")

	loadEnv()

	require.Equal(t, "from-dot-env", os.Getenv("ADMIN_KEY"))
}

// The key of the first start is saved for the next one, which starts with it.
func TestEnsureAdminKeySavesTheGeneratedKeyForTheNextStart(t *testing.T) {
	dir := chdir(t, nil)
	t.Setenv("ADMIN_KEY", "")

	previous := config.AdminKey
	t.Cleanup(func() { config.AdminKey = previous })

	config.AdminKey = ""

	require.NoError(t, ensureAdminKey())

	generated := config.AdminKey
	require.Len(t, generated, 48)

	saved, err := os.ReadFile(filepath.Join(dir, ".env.aiproxy.local"))
	require.NoError(t, err)
	require.Equal(t, "ADMIN_KEY="+generated+"\n", string(saved))

	// The next start: the environment names no key, the file does.
	config.AdminKey = ""

	loadEnv()

	require.Equal(t, generated, os.Getenv("ADMIN_KEY"))
}

func TestEnsureAdminKeyWarnsAboutTheExampleKey(t *testing.T) {
	var logs strings.Builder

	logger := logrus.StandardLogger()
	previousOutput := logger.Out
	logger.SetOutput(&logs)
	t.Cleanup(func() { logger.SetOutput(previousOutput) })

	previous := config.AdminKey
	t.Cleanup(func() { config.AdminKey = previous })

	config.AdminKey = exampleAdminKey

	require.NoError(t, ensureAdminKey())
	require.Contains(t, logs.String(), "ADMIN_KEY is the example value of the documentation")

	logs.Reset()

	config.AdminKey = "set-by-the-deployment"

	require.NoError(t, ensureAdminKey())
	require.NotContains(t, logs.String(), "example value")
}
