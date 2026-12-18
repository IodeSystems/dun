package harness

import (
	"os"
	"path/filepath"
	"strings"
)

// polyCacheEnv is what dun adds to a poly-lsp-mcp start so its parse cache
// never lands in the workspace (aw4 i_1m5r9bs115pykwr1tehq2p).
//
// poly-lsp-mcp (since v0.1.0, and the pinned v0.5.5) keeps an in-process
// index's cache at os.UserCacheDir()/poly-lsp-mcp/<base>-<hash of the
// root>/cache.gob — the user's cache dir, keyed by the workspace, as the
// daemon keeps its own under its home. It has no flag for that path; it
// falls back to <root>/.poly-lsp-mcp/cache.gob only when there is no user
// cache dir at all ($XDG_CACHE_HOME unset or relative, and no $HOME). The
// child inherits dun's environment, so that fallback is reachable exactly
// when dun's own os.UserCacheDir fails: then the child is given
// XDG_CACHE_HOME=$DUN_HOME/cache, an absolute dir that is not the
// workspace. A spec that sets XDG_CACHE_HOME or HOME itself is left alone.
//
// userCacheDir and dunHome are os.UserCacheDir and DunHome outside tests.
func polyCacheEnv(env []string, userCacheDir func() (string, error), dunHome string) []string {
	for _, kv := range env {
		if strings.HasPrefix(kv, "XDG_CACHE_HOME=") || strings.HasPrefix(kv, "HOME=") {
			return nil
		}
	}
	if _, err := userCacheDir(); err == nil {
		return nil
	}
	if !filepath.IsAbs(dunHome) {
		return nil // nothing absolute to point it at; poly-lsp-mcp decides
	}
	dir := filepath.Join(dunHome, "cache")
	_ = os.MkdirAll(dir, 0o700)
	return []string{"XDG_CACHE_HOME=" + dir}
}
