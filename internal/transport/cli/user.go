package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/example/user-service/internal/domain"
)

const userBase = "/api/user/v1/users"

func operations() []operation {
	return []operation{
		{"user get", "Read the authenticated profile or a public profile by ID", "", "user-id", getUser},
		{"user profile", "Update the caller's display name using the User owner", "display-name", "", profile},
		{"user set-status", "Apply an authorized User lifecycle transition via the bound admin Gateway", "user-id status", "", setStatus},
	}
}
func getUser(ctx context.Context, v values, _ io.Reader) (any, error) {
	id := v["user-id"]
	if id == "" {
		id = "me"
	}
	return OwnerRequest(ctx, "GET", userBase+"/"+id, nil, true)
}
func profile(ctx context.Context, v values, _ io.Reader) (any, error) {
	body, _ := json.Marshal(map[string]string{"display_name": v["display-name"]})
	return OwnerRequest(ctx, "PATCH", userBase+"/me", body, true)
}
func setStatus(ctx context.Context, v values, _ io.Reader) (any, error) {
	status := domain.UserStatus(strings.ToUpper(v["status"]))
	if !status.IsValid() {
		return nil, errors.New("unknown User status")
	}
	body, _ := json.Marshal(map[string]domain.UserStatus{"status": status})
	return OwnerRequest(ctx, "PATCH", "/api/user/admin/v1/users/"+v["user-id"]+"/status", body, true)
}
