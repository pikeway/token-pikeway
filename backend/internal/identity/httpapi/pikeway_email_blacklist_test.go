package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/identity"
)

// pikeway_email_blacklist_test.go verifies independent list saving and mandatory
// explicit confirmation before the batch account mutation reaches administration.

type pikewayBlacklistAdminFixture struct {
	UserAdministration
	saves, disables int
}

func (s *pikewayBlacklistAdminFixture) GetRegistrationEmailBlacklist(context.Context) ([]string, error) {
	return []string{}, nil
}

func (s *pikewayBlacklistAdminFixture) SetRegistrationEmailBlacklist(_ context.Context, emails []string) ([]string, []string, error) {
	s.saves++
	return emails, emails, nil
}

func (s *pikewayBlacklistAdminFixture) FindActiveUsersByBlacklistedEmails(context.Context, []string) ([]identity.User, error) {
	return []identity.User{}, nil
}

func (s *pikewayBlacklistAdminFixture) BatchDisableUsers(context.Context, []int64) (int, error) {
	s.disables++
	return 1, nil
}

func TestPikewayBlacklistRequiresSeparateConfirmedDisable(t *testing.T) {
	service := &pikewayBlacklistAdminFixture{}
	handler := &AdminUserHandler[any]{adminService: service}
	router := gin.New()
	registerEmailBlacklistRoutes(router.Group("/api/v1/admin"), handler)
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"PUT", "/api/v1/admin/settings/registration-email-blacklist", `{}`, http.StatusBadRequest},
		{"PUT", "/api/v1/admin/settings/registration-email-blacklist", `{"emails":[]}`, http.StatusOK},
		{"POST", "/api/v1/admin/users/batch-disable", `{"user_ids":[1]}`, http.StatusBadRequest},
		{"POST", "/api/v1/admin/users/batch-disable", `{"user_ids":[1],"confirm":false}`, http.StatusBadRequest},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		result := httptest.NewRecorder()
		router.ServeHTTP(result, req)
		require.Equal(t, tc.status, result.Code, result.Body.String())
	}
	require.Equal(t, 1, service.saves)
	require.Zero(t, service.disables, "list persistence and unconfirmed requests must not disable accounts")
	result := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/admin/users/batch-disable", strings.NewReader(`{"user_ids":[1],"confirm":true}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(result, req)
	require.Equal(t, http.StatusOK, result.Code, result.Body.String())
	require.Equal(t, 1, service.disables)
}
