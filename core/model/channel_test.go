//nolint:testpackage
package model

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestChannelMetadataPersistence(t *testing.T) {
	db, err := OpenSQLite(filepath.Join(t.TempDir(), "channels.db"))
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)

	previousDB := DB
	previousCaches := LoadModelCaches()
	DB = db
	t.Cleanup(func() {
		DB = previousDB

		modelCaches.Store(previousCaches)
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&Channel{}, &ModelConfig{}))
	require.NoError(t, db.Create(&ModelConfig{Model: "backup-test", Type: mode.Responses}).Error)

	channel := &Channel{
		Name:   "test-channel",
		Remark: "primary channel",
		Type:   ChannelTypeOpenAI,
		Models: []string{"backup-test"},
	}
	require.NoError(t, BatchInsertChannels([]*Channel{channel}))

	loaded, err := GetChannelByID(channel.ID)
	require.NoError(t, err)
	require.False(t, loaded.BackupOnly)
	require.Equal(t, "primary channel", loaded.Remark)

	for _, backupOnly := range []bool{true, false} {
		channel.BackupOnly = backupOnly
		require.NoError(t, UpdateChannel(channel, &ChannelPatch{BackupOnly: &backupOnly}))
		loaded, err = GetChannelByID(channel.ID)
		require.NoError(t, err)
		require.Equal(t, backupOnly, loaded.BackupOnly)

		infos, err := GetChannelsBasicInfoByIDs([]int{channel.ID})
		require.NoError(t, err)
		require.Len(t, infos, 1)
		require.Equal(t, backupOnly, infos[0].BackupOnly)
		require.Equal(t, "primary channel", infos[0].Remark)

		mc := LoadModelCaches()
		require.Contains(t, mc.EnabledModelsBySet[ChannelDefaultSet], "backup-test")
		require.Contains(t, mc.EnabledModelConfigsMap, "backup-test")
		require.Len(t, mc.EnabledModelConfigsBySet[ChannelDefaultSet], 1)
		require.Equal(
			t,
			backupOnly,
			mc.EnabledModel2ChannelsBySet[ChannelDefaultSet]["backup-test"][0].BackupOnly,
		)
	}

	for _, status := range []int{ChannelStatusEnabled, ChannelStatusDisabled, ChannelStatusEnabled, ChannelStatusDisabled} {
		require.NoError(t, UpdateChannelStatusByID(channel.ID, status))
		infos, err := GetChannelsBasicInfoByIDs([]int{channel.ID})
		require.NoError(t, err)
		require.Len(t, infos, 1)
		require.Equal(t, status, infos[0].Status)
	}

	require.NoError(
		t,
		db.Model(&Channel{}).Where("id = ?", channel.ID).Update("deleted_at", time.Now()).Error,
	)
	infos, err := GetChannelsBasicInfoByIDs([]int{channel.ID})
	require.NoError(t, err)
	require.Len(t, infos, 1)
	require.Equal(t, "test-channel", infos[0].Name)
	require.Equal(t, ChannelStatusDisabled, infos[0].Status)
}

func TestSearchChannelsEscapesLikeWildcards(t *testing.T) {
	db, err := OpenSQLite(filepath.Join(t.TempDir(), "channels-wildcard.db"))
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)

	previousDB, previousSQLite := DB, common.UsingSQLite
	DB, common.UsingSQLite = db, true
	t.Cleanup(func() {
		DB, common.UsingSQLite = previousDB, previousSQLite

		require.NoError(t, sqlDB.Close())
	})

	require.NoError(t, db.AutoMigrate(&Channel{}))

	for _, name := range []string{"dev_1", "dev-1", "devX1", "100%", "plain", "bang!", "bangX"} {
		require.NoError(t, DB.Create(&Channel{Name: name, Type: ChannelTypeOpenAI}).Error)
	}

	for _, test := range []struct {
		keyword string
		want    string
	}{
		{"dev_1", "dev_1"},
		{"%", "100%"},
		{"_", "dev_1"},
		{"bang!", "bang!"},
	} {
		channels, total, err := SearchChannels(test.keyword, 1, 20, ChannelFilter{}, "")
		require.NoError(t, err)
		require.EqualValues(t, 1, total, "keyword %q", test.keyword)
		require.Len(t, channels, 1)
		require.Equal(t, test.want, channels[0].Name)
	}
}

func TestChannelBackupOnlyYAMLAndJSON(t *testing.T) {
	t.Parallel()

	var item ChannelItem
	require.NoError(t, yaml.Unmarshal([]byte("name: backup\nbackup_only: true\n"), &item))
	require.True(t, item.BackupOnly)

	data, err := sonic.Marshal(&item.Channel)
	require.NoError(t, err)

	var decoded struct {
		BackupOnly bool `json:"backup_only"`
	}
	require.NoError(t, sonic.Unmarshal(data, &decoded))
	require.True(t, decoded.BackupOnly)
}
