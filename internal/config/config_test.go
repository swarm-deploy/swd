package config

import (
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInstallationURL(t *testing.T) {
	for _, raw := range []string{"http://host", "/relative", "https://u:p@host", "https://host/?", "https://host/#", "https://host?key=value", "https://host/#x", "https://:443", "https://host/path%0a"} {
		_, err := (Profile{URL: raw, Auth: "none"}).InstallationURL()
		assert.Error(t, err, raw)
	}
	for _, raw := range []string{"https://HOST:443/a/b/", "https://host/a/b"} {
		base, err := (Profile{URL: raw, Auth: "none"}).InstallationURL()
		require.NoError(t, err)
		assert.Equal(t, "https://host/a/b", base.String())
	}
}

func TestHTTPInstallationURL(t *testing.T) {
	for _, tt := range []struct{ raw, want string }{
		{"http://HOST:80/a/", "http://host/a"},
		{"http://192.168.1.100:8080/", "http://192.168.1.100:8080"},
		{"http://[::1]:443/", "http://[::1]:443"},
		{"https://host:80", "https://host:80"},
	} {
		base, err := (Profile{URL: tt.raw, Auth: "none", Insecure: true}).InstallationURL()
		require.NoError(t, err)
		assert.Equal(t, tt.want, base.String())
	}
	for _, raw := range []string{"ftp://host", "http://user:pass@host", "http://host/?x", "http://host/#x"} {
		_, err := (Profile{URL: raw, Auth: "none", Insecure: true}).InstallationURL()
		assert.Error(t, err, raw)
	}
}

func TestAtomicEdits(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, err := NewStore()
	require.NoError(t, err)
	var group sync.WaitGroup
	for i := range 10 {
		group.Go(func() {
			other, err := NewStore()
			if !assert.NoError(t, err) {
				return
			}
			assert.NoError(t, other.Update(t.Context(), func(c *Config) error {
				c.Contexts[fmt.Sprintf("profile-%d", i)] = Profile{URL: "https://host", Auth: "reverseProxy", Provider: "pomerium"}
				return nil
			}))
		})
	}
	group.Wait()
	c, err := store.Read()
	require.NoError(t, err)
	assert.Len(t, c.Contexts, 10)
	_, _, err = c.Resolve("")
	assert.Error(t, err)
	info, err := os.Stat(store.path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
}
