package tui

import "testing"

// An install hint is not "a server came up in the background": it stays in
// the conversation.
func TestSplashSays_NotTheSetupHint(t *testing.T) {
	m := tuiModel{}
	if m.splashSays(evMsg{"background": true, "action": "setup", "message": "rag: semantic search is off — /rag setup picks the models"}) {
		t.Error("the splash swallowed the install hint")
	}
}
