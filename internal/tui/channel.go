package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/relswitch"
	"github.com/iodesystems/dun/internal/textfmt"
)

// /upgrade --channel=release|source moves this dun to another channel
// (Carl 2026-11-10, docs/decisions.md). The channel is not a setting: it
// is how the installed binary was built, so after a switch plain /upgrade
// follows whatever is installed.
//
//   - source → release: the newest signed release goes over this binary's
//     file (the launcher's binary: to install.sh's ~/.local/bin/dun), even
//     when it is older than this build; both versions are said. A dun that
//     comes first on PATH is named, never removed.
//   - release → source: nothing is downloaded or built; it says to run
//     make install in the checkout.
//   - the channel this dun is already on: plain /upgrade.

// channelArg is the value of --channel=X or --channel X in args; ok false
// when there is no --channel.
func channelArg(args []string) (string, bool) {
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--channel="); ok {
			return v, true
		}
		if a == "--channel" {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", true
		}
	}
	return "", false
}

// Variables for the tests.
var (
	channelIsRelease = buildinfo.IsRelease
	channelExe       = buildinfo.SelfExe
	// newSwitcher is the release check that installs at target.
	newSwitcher = relswitch.NewSwitcher
)

// channelMsg is a switch's outcome.
type channelMsg struct {
	lines []string
	err   error
}

// channelSlash is /upgrade --channel=ch.
func channelSlash(m *tuiModel, ch string) tea.Cmd {
	switch ch {
	case "release":
		if channelIsRelease() {
			m.append(StDim.Render("already on the release channel (" + buildinfo.Version + ")"))
			return upgradeSlash(m, nil)
		}
		m.append(StDim.Render("channel: installing the newest release over this source build (" + buildinfo.Version + ")…"))
		return func() tea.Msg {
			lines, err := switchToRelease()
			return channelMsg{lines: lines, err: err}
		}
	case "source":
		if channelIsRelease() {
			m.append(stNote.Render("this dun is release " + buildinfo.Version + ": to switch to source, run `make install` in your dun checkout (nothing was downloaded or built)"))
			return nil
		}
		m.append(StDim.Render("already on the source channel (" + buildinfo.SelfOrigin().String() + ", " + buildinfo.Version + ")"))
		return upgradeSlash(m, nil)
	}
	m.append(StErr.Render("unknown channel " + quoteArg(ch) + ": --channel=release or --channel=source"))
	return nil
}

func quoteArg(s string) string { return `"` + textfmt.PlainLine(s) + `"` }

// channelDone shows a switch's outcome.
func (m *tuiModel) channelDone(msg channelMsg) {
	if msg.err != nil {
		m.append(StErr.Render("channel: not switched: " + textfmt.PlainLine(msg.err.Error()) + " — nothing was installed"))
		return
	}
	m.append(stNote.Render(strings.Join(msg.lines, "\n")))
}

// switchToRelease installs the newest release where SwitchTarget says and
// returns what to show (relswitch.ToRelease, shared with dund's /upgrade).
func switchToRelease() ([]string, error) {
	exe, err := channelExe()
	if err != nil {
		return nil, err
	}
	sw, err := relswitch.ToRelease(exe, newSwitcher)
	if err != nil {
		return nil, err
	}
	when := "it takes over when dun next starts"
	if askDundUpgrade(sw.Target, sw.To) {
		when = "dund moves to it at the next quiet moment"
	}
	return append(sw.Lines, when+" · plain /upgrade follows releases from now on · /upgrade --channel=source says how to go back"), nil
}
