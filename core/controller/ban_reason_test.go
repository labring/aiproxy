//nolint:testpackage
package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// openStatusDB returns a database with the group a and its token.
func openStatusDB(t *testing.T) (*gorm.DB, model.Token) {
	t.Helper()

	db, err := model.OpenSQLite(filepath.Join(t.TempDir(), "status.db"))
	require.NoError(t, err)

	prevDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = prevDB
	})

	require.NoError(t, db.AutoMigrate(&model.Group{}, &model.Token{}))

	require.NoError(t, db.Create(&model.Group{ID: "a"}).Error)

	token := model.Token{GroupID: "a", Name: "token"}
	require.NoError(t, db.Create(&token).Error)

	gin.SetMode(gin.TestMode)

	return db, token
}

func statusRoutes(t *testing.T, token model.Token) map[string]string {
	t.Helper()

	return map[string]string{
		"group":       "/api/group/a/status",
		"groups":      "/api/groups/batch_status",
		"token":       fmt.Sprintf("/api/tokens/%d/status", token.ID),
		"group token": fmt.Sprintf("/api/token/a/%d/status", token.ID),
	}
}

func postStatus(t *testing.T, router *gin.Engine, url, body string) *httptest.ResponseRecorder {
	t.Helper()

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		url,
		strings.NewReader(body),
	))

	return recorder
}

func TestStatusEndpointsRejectTooLongBanReason(t *testing.T) {
	db, token := openStatusDB(t)

	router := gin.New()
	router.POST("/api/group/:group/status", UpdateGroupStatus)
	router.POST("/api/groups/batch_status", UpdateGroupsStatus)
	router.POST("/api/tokens/:id/status", UpdateTokenStatus)
	router.POST("/api/token/:group/:id/status", UpdateGroupTokenStatus)

	for name, url := range statusRoutes(t, token) {
		for _, tooLong := range []string{
			strings.Repeat("a", model.MaxBanReasonLength+1),
			strings.Repeat("禁", model.MaxBanReasonLength+1),
		} {
			recorder := postStatus(t, router, url,
				fmt.Sprintf(`{"status":2,"groups":["a"],"ban_reason":%q}`, tooLong),
			)
			require.Equal(t, http.StatusBadRequest, recorder.Code, name)

			var (
				group model.Group
				saved model.Token
			)
			require.NoError(t, db.First(&group, "id = ?", "a").Error)
			require.NoError(t, db.First(&saved, token.ID).Error)
			require.Equal(t, model.GroupStatusEnabled, group.Status, name)
			require.Equal(t, model.TokenStatusEnabled, saved.Status, name)
			require.Empty(t, group.BanReason, name)
			require.Empty(t, saved.BanReason, name)
		}
	}
}

func TestStatusEndpointsStoreBanReason(t *testing.T) {
	db, token := openStatusDB(t)

	router := gin.New()
	router.POST("/api/group/:group/status", UpdateGroupStatus)
	router.POST("/api/groups/batch_status", UpdateGroupsStatus)
	router.POST("/api/tokens/:id/status", UpdateTokenStatus)
	router.POST("/api/token/:group/:id/status", UpdateGroupTokenStatus)

	for name, url := range statusRoutes(t, token) {
		recorder := postStatus(t, router, url,
			`{"status":2,"groups":["a"],"ban_reason":" leaked the key "}`,
		)
		require.Equal(t, http.StatusOK, recorder.Code, name)

		var (
			group model.Group
			saved model.Token
		)
		require.NoError(t, db.First(&group, "id = ?", "a").Error)
		require.NoError(t, db.First(&saved, token.ID).Error)

		// The reason stays on the one the endpoint disabled.
		switch name {
		case "group", "groups":
			require.Equal(t, model.GroupStatusDisabled, group.Status, name)
			require.Equal(t, "leaked the key", group.BanReason, name)
		case "token", "group token":
			require.Equal(t, model.TokenStatusDisabled, saved.Status, name)
			require.Equal(t, "leaked the key", saved.BanReason, name)
		}

		recorder = postStatus(
			t,
			router,
			url,
			`{"status":1,"groups":["a"],"ban_reason":"left over"}`,
		)
		require.Equal(t, http.StatusOK, recorder.Code, name)

		require.NoError(t, db.First(&group, "id = ?", "a").Error)
		require.NoError(t, db.First(&saved, token.ID).Error)
		require.Equal(t, model.GroupStatusEnabled, group.Status, name)
		require.Equal(t, model.TokenStatusEnabled, saved.Status, name)
		require.Empty(t, group.BanReason, name)
		require.Empty(t, saved.BanReason, name)
	}
}
