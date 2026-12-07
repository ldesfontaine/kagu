package directory_test

import (
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

func TestR_SEC_8_EnvNamesThatSmellSecret(t *testing.T) {
	for name, want := range map[string]bool{
		"POSTGRES_PASSWORD": true, "DB_PASSWD": true, "APP_SECRET": true, "api_key": true,
		"GITHUB_TOKEN": true, "TZ": false, "PORT": false, "APP_URL": false,
	} {
		if got := directory.EnvNameLooksSecret(name); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}
