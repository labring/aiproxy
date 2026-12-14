//nolint:testpackage
package task

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/config"
	"github.com/labring/aiproxy/core/common/ipblack"
	"github.com/labring/aiproxy/core/model"
	"github.com/stretchr/testify/require"
)

func TestDetectIPGroupsBansByMode(t *testing.T) {
	prevUsingSQLite := common.UsingSQLite
	common.UsingSQLite = true

	prevDB, prevLogDB := model.DB, model.LogDB
	prevThreshold := config.GetIPGroupsThreshold()
	prevBanThreshold := config.GetIPGroupsBanThreshold()

	t.Cleanup(func() {
		common.UsingSQLite = prevUsingSQLite

		model.DB, model.LogDB = prevDB, prevLogDB

		config.SetIPGroupsThreshold(prevThreshold)
		config.SetIPGroupsBanThreshold(prevBanThreshold)
		config.SetIPGroupsBanMode("")
	})

	config.SetIPGroupsThreshold(2)
	config.SetIPGroupsBanThreshold(3)

	const (
		bannedIP    = "203.0.113.1"
		reportedIP  = "203.0.113.2"
		banReason   = "Auto-banned: IP " + bannedIP + " used 3 groups in an hour (ban threshold 3)"
		bannedGroup = "banned-"
	)

	for _, mode := range []string{config.BanModeGroup, config.BanModeToken} {
		t.Run(mode, func(t *testing.T) {
			db, err := model.OpenSQLite(filepath.Join(t.TempDir(), "ip_groups.db"))
			require.NoError(t, err)

			model.DB, model.LogDB = db, db

			require.NoError(t, db.AutoMigrate(
				&model.Group{}, &model.Token{}, &model.Log{}, &model.RequestDetail{},
			))

			groupIDs := []string{
				bannedGroup + "a", bannedGroup + "b", bannedGroup + "c", "reported",
			}

			for _, group := range groupIDs {
				require.NoError(t, db.Create(&model.Group{ID: group}).Error)
				require.NoError(t, db.Create(&model.Token{
					GroupID: group,
					Name:    model.EmptyNullString("key"),
				}).Error)
			}

			now := time.Now()
			for _, row := range []struct{ ip, group string }{
				{bannedIP, bannedGroup + "a"},
				{bannedIP, bannedGroup + "b"},
				{bannedIP, bannedGroup + "c"},
				// Two groups are under the ban threshold: the IP is reported only.
				{reportedIP, bannedGroup + "a"},
				{reportedIP, "reported"},
			} {
				require.NoError(t, db.Table("logs").Create(map[string]any{
					"request_at": now,
					"created_at": now,
					"ip":         row.ip,
					"group_id":   row.group,
					"model":      "gpt-5.4",
				}).Error)
			}

			config.SetIPGroupsBanMode(mode)
			detectIPGroups()

			var (
				groups []model.Group
				tokens []model.Token
			)
			require.NoError(t, db.Order("id").Find(&groups).Error)
			require.NoError(t, db.Order("group_id").Find(&tokens).Error)

			for i := range groups {
				// The reported IP is under the ban threshold: its other group
				// is the last one by id and stays as it is.
				if i == len(groups)-1 {
					require.Equal(t, model.GroupStatusEnabled, groups[i].Status, groups[i].ID)
					require.Equal(t, model.TokenStatusEnabled, tokens[i].Status, tokens[i].GroupID)
					require.Empty(t, groups[i].BanReason, groups[i].ID)
					require.Empty(t, tokens[i].BanReason, tokens[i].GroupID)

					continue
				}

				// The reason is left on what the ban disabled.
				if mode == config.BanModeToken {
					require.Equal(t, model.GroupStatusEnabled, groups[i].Status, groups[i].ID)
					require.Empty(t, groups[i].BanReason, groups[i].ID)
					require.Equal(t, model.TokenStatusDisabled, tokens[i].Status, tokens[i].GroupID)
					require.Equal(t, banReason, tokens[i].BanReason, tokens[i].GroupID)
				} else {
					require.Equal(t, model.GroupStatusDisabled, groups[i].Status, groups[i].ID)
					require.Equal(t, banReason, groups[i].BanReason, groups[i].ID)
					require.Equal(t, model.TokenStatusEnabled, tokens[i].Status, tokens[i].GroupID)
					require.Empty(t, tokens[i].BanReason, tokens[i].GroupID)
				}
			}

			require.True(t, ipblack.GetIPIsBlockAnyWay(t.Context(), bannedIP))
			require.False(t, ipblack.GetIPIsBlockAnyWay(t.Context(), reportedIP))
		})
	}
}
