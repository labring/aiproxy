//nolint:testpackage
package task

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/config"
	"github.com/labring/aiproxy/core/common/ipblack"
	"github.com/labring/aiproxy/core/common/notify"
	"github.com/labring/aiproxy/core/model"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// recordingNotifier keeps what the checks send, so a test can tell which
// address they mentioned.
type recordingNotifier struct {
	mu       sync.Mutex
	messages []string
}

func (n *recordingNotifier) Notify(_ notify.Level, title, message string) {
	n.add(title, message)
}

func (n *recordingNotifier) NotifyThrottle(
	_ notify.Level,
	_ string,
	_ time.Duration,
	title,
	message string,
) {
	n.add(title, message)
}

func (n *recordingNotifier) add(title, message string) {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.messages = append(n.messages, title+"\n"+message)
}

func (n *recordingNotifier) mentioned(text string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()

	return slices.ContainsFunc(n.messages, func(message string) bool {
		return strings.Contains(message, text)
	})
}

// useIPGroupsCheck turns the IP groups check on with the given thresholds,
// records what it sends, and gives the following tests their own settings.
func useIPGroupsCheck(t *testing.T, threshold, banThreshold int64) *recordingNotifier {
	t.Helper()

	prevUsingSQLite := common.UsingSQLite
	common.UsingSQLite = true

	prevDB, prevLogDB := model.DB, model.LogDB
	prevThreshold := config.GetIPGroupsThreshold()
	prevBanThreshold := config.GetIPGroupsBanThreshold()
	prevWhitelist := config.GetIPGroupsWhitelist()

	notifier := &recordingNotifier{}
	notify.SetDefaultNotifier(notifier)

	t.Cleanup(func() {
		common.UsingSQLite = prevUsingSQLite

		model.DB, model.LogDB = prevDB, prevLogDB

		config.SetIPGroupsThreshold(prevThreshold)
		config.SetIPGroupsBanThreshold(prevBanThreshold)
		config.SetIPGroupsBanMode("")
		config.SetIPGroupsWhitelist(prevWhitelist)

		notify.SetDefaultNotifier(&notify.StdNotifier{})
	})

	config.SetIPGroupsThreshold(threshold)
	config.SetIPGroupsBanThreshold(banThreshold)
	config.SetIPGroupsBanMode("")
	config.SetIPGroupsWhitelist(nil)

	return notifier
}

// openIPGroupsDB returns a database with the groups, each holding one
// enabled token, and the log table the IP groups check reads.
func openIPGroupsDB(t *testing.T, groups ...string) *gorm.DB {
	t.Helper()

	db, err := model.OpenSQLite(filepath.Join(t.TempDir(), "ip_groups.db"))
	require.NoError(t, err)

	model.DB, model.LogDB = db, db

	require.NoError(t, db.AutoMigrate(
		&model.Group{}, &model.Token{}, &model.Log{}, &model.RequestDetail{},
	))

	for _, group := range groups {
		require.NoError(t, db.Create(&model.Group{ID: group}).Error)
		require.NoError(t, db.Create(&model.Token{
			GroupID: group,
			Name:    model.EmptyNullString("key"),
		}).Error)
	}

	return db
}

// logIPGroups records that the IP used each of the groups within the hour.
func logIPGroups(t *testing.T, db *gorm.DB, ip string, groups ...string) {
	t.Helper()

	now := time.Now()
	for _, group := range groups {
		require.NoError(t, db.Table("logs").Create(map[string]any{
			"request_at": now,
			"created_at": now,
			"ip":         ip,
			"group_id":   group,
			"model":      "gpt-5.4",
		}).Error)
	}
}

type banState struct {
	Status    int
	BanReason string
}

// states returns the status and the ban reason of every group and of the
// token of every group, both by group.
func states(t *testing.T, db *gorm.DB) (map[string]banState, map[string]banState) {
	t.Helper()

	var (
		groups []model.Group
		tokens []model.Token
	)
	require.NoError(t, db.Order("id").Find(&groups).Error)
	require.NoError(t, db.Order("group_id").Find(&tokens).Error)

	groupStates := make(map[string]banState, len(groups))
	for _, group := range groups {
		groupStates[group.ID] = banState{Status: group.Status, BanReason: group.BanReason}
	}

	tokenStates := make(map[string]banState, len(tokens))
	for _, token := range tokens {
		tokenStates[token.GroupID] = banState{Status: token.Status, BanReason: token.BanReason}
	}

	return groupStates, tokenStates
}

// report returns the start of what the check sends about an IP.
func report(ip string, groups int) string {
	return fmt.Sprintf("IP %s is using %d groups", ip, groups)
}

func TestDetectIPGroupsBansByMode(t *testing.T) {
	notifier := useIPGroupsCheck(t, 2, 3)

	bannedGroups := []string{"banned-a", "banned-b", "banned-c"}

	for _, tc := range []struct {
		mode       string
		bannedIP   string
		reportedIP string
		disabled   string
	}{
		{
			mode:       config.BanModeGroup,
			bannedIP:   "203.0.113.1",
			reportedIP: "203.0.113.2",
			disabled:   "IP and all groups have been disabled.",
		},
		{
			mode:       config.BanModeToken,
			bannedIP:   "203.0.113.3",
			reportedIP: "203.0.113.4",
			disabled:   "IP and all tokens of these groups have been disabled.",
		},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			db := openIPGroupsDB(t, append(slices.Clone(bannedGroups), "reported")...)
			logIPGroups(t, db, tc.bannedIP, bannedGroups...)
			// Two groups are under the ban threshold: the IP is reported only.
			logIPGroups(t, db, tc.reportedIP, "banned-a", "reported")

			config.SetIPGroupsBanMode(tc.mode)
			detectIPGroups()

			groups, tokens := states(t, db)

			enabledGroup := banState{Status: model.GroupStatusEnabled}
			enabledToken := banState{Status: model.TokenStatusEnabled}
			banReason := "Auto-banned: IP " + tc.bannedIP + " used 3 groups in an hour (ban threshold 3)"

			for _, group := range bannedGroups {
				if tc.mode == config.BanModeToken {
					require.Equal(t, enabledGroup, groups[group], group)
					require.Equal(
						t,
						banState{model.TokenStatusDisabled, banReason},
						tokens[group],
						group,
					)
				} else {
					require.Equal(
						t,
						banState{model.GroupStatusDisabled, banReason},
						groups[group],
						group,
					)
					require.Equal(t, enabledToken, tokens[group], group)
				}
			}

			require.Equal(t, enabledGroup, groups["reported"])
			require.Equal(t, enabledToken, tokens["reported"])

			require.True(t, notifier.mentioned(report(tc.bannedIP, 3)))
			require.True(t, notifier.mentioned(tc.disabled))
			require.True(
				t,
				notifier.mentioned(report(tc.reportedIP, 2)+" (exceeds threshold of 2)"),
			)
			require.True(t, ipblack.GetIPIsBlockAnyWay(t.Context(), tc.bannedIP))
			require.False(t, ipblack.GetIPIsBlockAnyWay(t.Context(), tc.reportedIP))
		})
	}
}

func TestDetectIPGroupsLeavesWhitelistedIPsAlone(t *testing.T) {
	notifier := useIPGroupsCheck(t, 2, 3)

	config.SetIPGroupsWhitelist([]string{"203.0.113.5", "198.51.100.0/24"})

	const (
		// Listed as an address.
		sharedIP = "203.0.113.5"
		// Inside a listed range.
		officeIP = "198.51.100.7"

		abusiveIP = "203.0.113.9"
	)

	sharedGroups := []string{"shared-a", "shared-b", "shared-c"}
	officeGroups := []string{"office-a", "office-b", "office-c"}
	abusiveGroups := []string{"abusive-a", "abusive-b", "abusive-c"}

	db := openIPGroupsDB(t, slices.Concat(sharedGroups, officeGroups, abusiveGroups)...)
	logIPGroups(t, db, sharedIP, sharedGroups...)
	logIPGroups(t, db, officeIP, officeGroups...)
	logIPGroups(t, db, abusiveIP, abusiveGroups...)

	detectIPGroups()

	groups, tokens := states(t, db)

	// The whitelisted addresses are neither reported nor banned.
	for _, group := range slices.Concat(sharedGroups, officeGroups) {
		require.Equal(t, banState{Status: model.GroupStatusEnabled}, groups[group], group)
		require.Equal(t, banState{Status: model.TokenStatusEnabled}, tokens[group], group)
	}

	require.False(t, notifier.mentioned(sharedIP))
	require.False(t, notifier.mentioned(officeIP))
	require.False(t, ipblack.GetIPIsBlockAnyWay(t.Context(), sharedIP))
	require.False(t, ipblack.GetIPIsBlockAnyWay(t.Context(), officeIP))

	// The address that is not on the list is banned as usual.
	banReason := "Auto-banned: IP " + abusiveIP + " used 3 groups in an hour (ban threshold 3)"

	for _, group := range abusiveGroups {
		require.Equal(t, banState{model.GroupStatusDisabled, banReason}, groups[group], group)
	}

	require.True(t, notifier.mentioned(report(abusiveIP, 3)))
	require.True(t, ipblack.GetIPIsBlockAnyWay(t.Context(), abusiveIP))
}
