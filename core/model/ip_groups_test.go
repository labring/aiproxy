package model_test

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/model"
	"github.com/stretchr/testify/require"
)

func TestGetIPGroupsSkipsRowsWithoutIPOrGroup(t *testing.T) {
	prevUsingSQLite := common.UsingSQLite
	common.UsingSQLite = true
	t.Cleanup(func() {
		common.UsingSQLite = prevUsingSQLite
	})

	db, err := model.OpenSQLite(filepath.Join(t.TempDir(), "logs.db"))
	require.NoError(t, err)

	prevLogDB := model.LogDB
	model.LogDB = db
	t.Cleanup(func() {
		model.LogDB = prevLogDB
	})

	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.RequestDetail{}))

	now := time.Unix(1777052048, 0)

	for _, row := range []struct{ ip, group string }{
		{"203.0.113.7", "group-a"},
		{"203.0.113.7", "group-b"},
		// A row without an IP or without a group does not tell who uses what.
		{"", "group-a"},
		{"", "group-b"},
		{"198.51.100.7", ""},
		{"198.51.100.7", "group-a"},
	} {
		result := db.Table("logs").Create(map[string]any{
			"request_at": now,
			"created_at": now,
			"ip":         row.ip,
			"group_id":   row.group,
			"model":      "gpt-5.4",
		})
		require.NoError(t, result.Error)
	}

	got, err := model.GetIPGroups(2, time.Time{}, time.Time{})
	require.NoError(t, err)

	for _, groups := range got {
		slices.Sort(groups)
	}

	require.Equal(t, map[string][]string{"203.0.113.7": {"group-a", "group-b"}}, got)
}
