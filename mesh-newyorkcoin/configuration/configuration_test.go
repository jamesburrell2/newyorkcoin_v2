package configuration

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/coinbase/rosetta-sdk-go/types"
	"github.com/stretchr/testify/require"
)

func base(t *testing.T) {
	for k, v := range map[string]string{"MODE": "ONLINE", "NETWORK": "MAINNET", "PORT": "8006", "EXTERNAL_RPC": "true",
		"RPC_USER": "someuser", "RPC_PASSWORD": "topsecretvalue"} {
		t.Setenv(k, v)
	}
}

func TestCredentialsNeverPrinted(t *testing.T) {
	base(t)
	c, err := LoadConfiguration(t.TempDir())
	require.NoError(t, err)
	require.Equal(t, "topsecretvalue", c.RPCPassword)
	for _, s := range []string{types.PrintStruct(c), fmt.Sprintf("%v", c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c)} {
		require.NotContains(t, s, "topsecretvalue")
		require.NotContains(t, s, "someuser")
	}
}

func TestCookieFileSuppliesLogin(t *testing.T) {
	base(t)
	t.Setenv("RPC_USER", "")
	t.Setenv("RPC_PASSWORD", "")
	f := filepath.Join(t.TempDir(), ".cookie")
	require.NoError(t, os.WriteFile(f, []byte("__cookie__:abc:def\n"), 0o600))
	t.Setenv("RPC_COOKIE_FILE", f)
	c, err := LoadConfiguration(t.TempDir())
	require.NoError(t, err)
	user, pass, err := c.RPCLogin()
	require.NoError(t, err)
	require.Equal(t, "__cookie__", user)
	require.Equal(t, "abc:def", pass)
}

func TestDataFoldersArePrivate(t *testing.T) {
	base(t)
	c, err := LoadConfiguration(t.TempDir())
	require.NoError(t, err)
	s, err := os.Stat(c.IndexerPath)
	require.NoError(t, err)
	require.EqualValues(t, 0o700, s.Mode().Perm())
}

func TestInvalidSettingsAreRefused(t *testing.T) {
	for k, v := range map[string]string{"MODE": "x", "NETWORK": "", "PORT": "70000", "RPC_PORT": "0", "INDEX_WORKERS": "-1", "INDEX_CACHE_MB": "a"} {
		t.Run(k, func(t *testing.T) {
			base(t)
			t.Setenv(k, v)
			_, err := LoadConfiguration(t.TempDir())
			require.Error(t, err)
		})
	}
}
