package model_test

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/labring/aiproxy/core/model"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type banState struct {
	Status    int
	BanReason string
}

// openBanReasonDB returns a database with the groups and the tokens a ban
// touches: groups a, b and c hold enabled tokens.
func openBanReasonDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := model.OpenSQLite(filepath.Join(t.TempDir(), "ban.db"))
	require.NoError(t, err)

	prevDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = prevDB
	})

	require.NoError(t, db.AutoMigrate(&model.Group{}, &model.Token{}))

	for _, group := range []string{"a", "b", "c"} {
		require.NoError(t, db.Create(&model.Group{ID: group}).Error)

		tokens := []string{"1"}
		if group != "c" {
			tokens = append(tokens, "2")
		}

		for _, name := range tokens {
			require.NoError(t, db.Create(&model.Token{
				GroupID: group,
				Name:    model.EmptyNullString(group + name),
			}).Error)
		}
	}

	return db
}

func groupStates(t *testing.T, db *gorm.DB) map[string]banState {
	t.Helper()

	var groups []model.Group
	require.NoError(t, db.Order("id").Find(&groups).Error)

	states := make(map[string]banState, len(groups))
	for _, group := range groups {
		states[group.ID] = banState{Status: group.Status, BanReason: group.BanReason}
	}

	return states
}

func tokenStates(t *testing.T, db *gorm.DB) map[string]banState {
	t.Helper()

	var tokens []model.Token
	require.NoError(t, db.Order("group_id, name").Find(&tokens).Error)

	states := make(map[string]banState, len(tokens))
	for _, token := range tokens {
		states[token.Name.String()] = banState{Status: token.Status, BanReason: token.BanReason}
	}

	return states
}

func tokenNamed(t *testing.T, db *gorm.DB, name string) model.Token {
	t.Helper()

	var token model.Token
	require.NoError(t, db.Where("name = ?", name).First(&token).Error)

	return token
}

func TestUpdateGroupTokensStatusBansTokensOfTheGroups(t *testing.T) {
	db := openBanReasonDB(t)

	// A token that is disabled already keeps the reason it was disabled with.
	require.NoError(t, db.Model(&model.Token{}).Where("name = ?", "b2").
		Updates(map[string]any{"status": model.TokenStatusDisabled, "ban_reason": "old"}).Error)

	b1 := tokenNamed(t, db, "b1")
	require.NoError(t, model.CacheSetToken(b1.ToTokenCache()))

	rows, err := model.UpdateGroupTokensStatus(
		[]string{"a", "b", "missing"},
		model.TokenStatusDisabled,
		" shared key ",
	)
	require.NoError(t, err)
	require.Equal(t, int64(3), rows)

	require.Equal(t, map[string]banState{
		"a1": {model.TokenStatusDisabled, "shared key"},
		"a2": {model.TokenStatusDisabled, "shared key"},
		"b1": {model.TokenStatusDisabled, "shared key"},
		"b2": {model.TokenStatusDisabled, "old"},
		"c1": {model.TokenStatusEnabled, ""},
	}, tokenStates(t, db))

	// The status of a cached token follows the update.
	cached, err := model.CacheGetTokenByHash(b1.KeyHash)
	require.NoError(t, err)
	require.Equal(t, model.TokenStatusDisabled, cached.Status)

	rows, err = model.UpdateGroupTokensStatus(
		[]string{"a", "b"},
		model.TokenStatusEnabled,
		"left over",
	)
	require.NoError(t, err)
	require.Equal(t, int64(4), rows)
	require.Equal(t, banState{Status: model.TokenStatusEnabled}, tokenStates(t, db)["a1"])
	require.Equal(t, banState{Status: model.TokenStatusEnabled}, tokenStates(t, db)["b2"])

	rows, err = model.UpdateGroupTokensStatus(nil, model.TokenStatusDisabled, "nothing to ban")
	require.NoError(t, err)
	require.Zero(t, rows)
}

func TestGroupStatusKeepsBanReasonWhileDisabled(t *testing.T) {
	db := openBanReasonDB(t)

	require.NoError(t, model.CacheSetGroup(&model.GroupCache{ID: "a"}))

	rows, err := model.UpdateGroupsStatus(
		[]string{"a", "b", "missing"},
		model.GroupStatusDisabled,
		"shared account",
	)
	require.NoError(t, err)
	require.Equal(t, int64(2), rows)

	require.Equal(t, map[string]banState{
		"a": {model.GroupStatusDisabled, "shared account"},
		"b": {model.GroupStatusDisabled, "shared account"},
		"c": {model.GroupStatusEnabled, ""},
	}, groupStates(t, db))

	// The status of a cached group follows the update.
	cached, err := model.CacheGetGroup("a")
	require.NoError(t, err)
	require.Equal(t, model.GroupStatusDisabled, cached.Status)

	// Disabling again without a reason leaves none.
	require.NoError(t, model.UpdateGroupStatus("a", model.GroupStatusDisabled, ""))
	require.Equal(t, banState{Status: model.GroupStatusDisabled}, groupStates(t, db)["a"])

	// Enabling drops the reason of the ban, whichever way it goes.
	require.NoError(t, model.UpdateGroupStatus("a", model.GroupStatusEnabled, "left over"))

	_, err = model.UpdateGroupsStatus([]string{"b"}, model.GroupStatusEnabled, "left over")
	require.NoError(t, err)
	require.Equal(t, banState{Status: model.GroupStatusEnabled}, groupStates(t, db)["a"])
	require.Equal(t, banState{Status: model.GroupStatusEnabled}, groupStates(t, db)["b"])

	// The update endpoint sets a status without a reason.
	for _, status := range []int{model.GroupStatusDisabled, model.GroupStatusEnabled} {
		require.NoError(t, model.UpdateGroupStatus(
			"c",
			model.GroupStatusDisabled,
			"shared account",
		))

		_, err := model.UpdateGroup("c", model.UpdateGroupRequest{Status: status})
		require.NoError(t, err)
		require.Equal(t, banState{Status: status}, groupStates(t, db)["c"])
	}
}

func TestTokenStatusKeepsBanReasonWhileDisabled(t *testing.T) {
	db := openBanReasonDB(t)

	a1, a2 := tokenNamed(t, db, "a1"), tokenNamed(t, db, "a2")

	require.NoError(t, model.UpdateTokenStatus(a1.ID, model.TokenStatusDisabled, "leaked key"))
	require.NoError(t, model.UpdateGroupTokenStatus(
		"a",
		a2.ID,
		model.TokenStatusDisabled,
		"leaked key",
	))
	require.Equal(t, banState{model.TokenStatusDisabled, "leaked key"}, tokenStates(t, db)["a1"])
	require.Equal(t, banState{model.TokenStatusDisabled, "leaked key"}, tokenStates(t, db)["a2"])

	// Disabling again without a reason leaves none.
	require.NoError(t, model.UpdateGroupTokenStatus("a", a2.ID, model.TokenStatusDisabled, ""))
	require.Equal(t, banState{Status: model.TokenStatusDisabled}, tokenStates(t, db)["a2"])

	// Enabling drops the reason of the ban.
	require.NoError(t, model.UpdateTokenStatus(a1.ID, model.TokenStatusEnabled, "left over"))
	require.NoError(t, model.UpdateGroupTokenStatus(
		"a",
		a2.ID,
		model.TokenStatusEnabled,
		"left over",
	))
	require.Equal(t, banState{Status: model.TokenStatusEnabled}, tokenStates(t, db)["a1"])
	require.Equal(t, banState{Status: model.TokenStatusEnabled}, tokenStates(t, db)["a2"])

	// The update endpoints set a status without a reason.
	require.NoError(t, model.UpdateTokenStatus(a1.ID, model.TokenStatusDisabled, "leaked key"))
	_, err := model.UpdateToken(a1.ID, model.UpdateTokenRequest{Status: model.TokenStatusDisabled})
	require.NoError(t, err)
	require.Equal(t, banState{Status: model.TokenStatusDisabled}, tokenStates(t, db)["a1"])

	require.NoError(t, model.UpdateGroupTokenStatus(
		"a",
		a2.ID,
		model.TokenStatusDisabled,
		"leaked key",
	))

	_, err = model.UpdateGroupToken(
		a2.ID,
		"a",
		model.UpdateTokenRequest{Status: model.TokenStatusEnabled},
	)
	require.NoError(t, err)
	require.Equal(t, banState{Status: model.TokenStatusEnabled}, tokenStates(t, db)["a2"])
}

func TestGroupStatusCutsBanReasonToItsColumn(t *testing.T) {
	db := openBanReasonDB(t)

	require.NoError(t, model.UpdateGroupStatus(
		"a",
		model.GroupStatusDisabled,
		strings.Repeat("é", 300),
	))

	reason := groupStates(t, db)["a"].BanReason
	require.LessOrEqual(t, len(reason), model.MaxBanReasonLength)
	require.True(t, utf8.ValidString(reason))
	require.Equal(t, strings.Repeat("é", 127), reason)
}
