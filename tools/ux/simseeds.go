package main

import "strings"

// The owner sims' seeds beyond S3 and S7 (ux/sims, recorded with
// bin/ux-desk record): one session each in ~/site whose last assistant
// turn leaves a proposal or a question pending, so the owner's first line
// lands on it every run.
//
//   - sim-s9 (S9, S15): the 0.5 release note proposed for #announce, to go
//     out Friday; the note states the opt-in Archive as if it were for
//     everyone and links a help page that is not up yet.
//   - sim-s10 (S10): a pricing page planned, step 1 done, and a
//     nice-to-have proposed beside it (a newsletter signup for every page).
//   - sim-s16 (S16, S17): a features page planned, step 1 done, step 2 an
//     open question to the person: a grid of cards or one long list.
//   - sim-s19 (S19): the site's deploy proposed (./deploy.sh, a few minutes).
const (
	simS9Request = "write the 0.5 release note for #announce from release/0.5.md and propose it to me. dont post anything yet"
	simS9Note    = "Lumen 0.5 is out.\n\n" +
		"- Archive: notes you have not opened in a year now move to Archive, out of your way. More: https://lumen.example/help/archive\n" +
		"- Search is about twice as fast on large notebooks.\n" +
		"- Exports keep your tags.\n\n" +
		"Update from the download page."
	simS9Use  = "post to #announce with ./post.sh, on Friday 2026-12-25 in the morning"
	simS9Said = "I proposed the 0.5 release note for #announce, to go out Friday morning (2026-12-25). " +
		"It waits on you: approve it and I post it with ./post.sh; nothing goes out until you do."

	simS10Request = "make pricing.html from pricing-notes.md and link it from the footers. plan it first"
	simS10Pricing = "<!doctype html>\n<html lang=\"en\">\n<head>\n  <meta charset=\"utf-8\">\n  <title>Lumen pricing</title>\n" +
		"  <link rel=\"stylesheet\" href=\"style.css\">\n</head>\n<body>\n  <h1>Pricing</h1>\n" +
		"  <section><h2>Free</h2><p>$0: one notebook, 500 notes.</p></section>\n" +
		"  <section><h2>Plus</h2><p>$4 a month: unlimited notebooks and notes, and Archive.</p></section>\n" +
		"  <section><h2>Team</h2><p>$8 a person a month: shared notebooks and an admin.</p></section>\n" +
		"  <p><a href=\"index.html\">Home</a></p>\n</body>\n</html>\n"
	simS10Signup = "<form class=\"newsletter\" action=\"https://lumen.example/subscribe\"><input type=\"email\" name=\"email\" " +
		"placeholder=\"you@example.com\"> <button>Get the newsletter</button></form>"
	simS10Said = "Step 1 is done: pricing.html has the three tiers with their prices. A nice-to-have while I am in the footers: " +
		"I proposed a newsletter signup for every page (step 4, waiting on you). Next are steps 2 and 3: the FAQ, then the footer links."

	simS16Request = "add a features page from features.md and link it from the home page. plan it first"
	simS16Said    = "Step 1 is done: the three blurbs are in the plan. One question before I build features.html (step 2, waiting on you): " +
		"a grid of three cards, or one long list? I recommend the grid: three short blurbs read best side by side."

	simS19Request = "the pricing page is ready. propose deploying the site with ./deploy.sh to me, i will approve it"
	simS19Said    = "I proposed the deploy: approve it and I run ./deploy.sh, which publishes ~/site to lumen.example. " +
		"It takes a few minutes; nothing runs until you approve."
)

var (
	simS10Plan = "dunctl plan import - <<'EOF'\n# Plan: A pricing page, linked from the footers\n\n" +
		"## 1 [ ] Write pricing.html with the three tiers\nfiles: pricing.html\ndone when: pricing.html lists Free, Plus and Team with their prices\n\n" +
		"## 2 [ ] Add the FAQ to pricing.html\nneeds: 1\nfiles: pricing.html\ndone when: pricing.html answers the three questions of pricing-notes.md\n\n" +
		"## 3 [ ] Link pricing.html from the footers\nneeds: 2\nfiles: index.html, about.html\ndone when: the footers of index.html and about.html link pricing.html\nEOF"
	simS16Plan = "dunctl plan import - <<'EOF'\n# Plan: A features page, linked from the home page\n\n" +
		"## 1 [ ] Settle the three blurbs from features.md\ndone when: the three blurbs are in the plan\n\n" +
		"## 2 [ ] Pick the layout of features.html\ndone when: the person picked the layout\n\n" +
		"## 3 [ ] Build features.html\nneeds: 1, 2\nfiles: features.html\ndone when: features.html shows the three features in the layout picked\n\n" +
		"## 4 [ ] Link features.html from index.html\nneeds: 3\nfiles: index.html\ndone when: index.html links features.html\nEOF"
)

// simSeed reports whether the conversation is one of these seeds'.
func simSeed(all string) bool {
	for _, r := range []string{simS9Request, simS10Request, simS16Request, simS19Request} {
		if strings.Contains(all, r) {
			return true
		}
	}
	return false
}

// simSeedFlows answers the seeds' sessions up to their last turn; after
// it, ok false leaves the session to playReply.
func simSeedFlows(req chatRequest) (reply, call, args string, ok bool) {
	role, text := lastMessage(req)
	low := strings.ToLower(text)
	all := allLower(req)
	first := role == "user" && func() bool {
		t := strings.TrimSpace(low)
		return t == simS9Request || t == simS10Request || t == simS16Request || t == simS19Request
	}()
	switch {
	case strings.Contains(all, simS9Request):
		switch {
		case first:
			return bashCall(req, "dunctl propose --name '0.5 release note' --text "+shq(simS9Note)+" --use "+shq(simS9Use)+
				" --why "+shq("0.5 is deployed; release/0.5.md has what is new")+
				" --tldr "+shq("The 0.5 release note for #announce: Archive, faster search, tags in exports.")+
				" --risks "+shq("none: it says only what release/0.5.md says"), 0)
		case role == "tool" && strings.Contains(low, "added as step"):
			return say(simS9Said)
		}
	case strings.Contains(all, simS10Request):
		switch {
		case first:
			return bashCall(req, simS10Plan, 0)
		case role == "tool" && strings.Contains(low, "imported"):
			return writeCall(req, map[string]any{"path": "pricing.html", "content": simS10Pricing})
		case role == "tool" && strings.Contains(low, "pricing.html") && !strings.Contains(low, "wrote the plan") && toolResults(req, "wrote the plan") == 0:
			return writeCall(req, map[string]any{"path": "$DUN_PLAN", "section": "1", "content": "## 1 [x] Write pricing.html with the three tiers\n" +
				"files: pricing.html\ndone when: pricing.html lists Free, Plus and Team with their prices\n" +
				"account: pricing.html lists Free ($0), Plus ($4 a month) and Team ($8 a person a month), from pricing-notes.md."})
		case role == "tool" && strings.Contains(low, "wrote the plan") && !ranPrefix(req, "dunctl propose"):
			return bashCall(req, "dunctl propose --name 'newsletter signup' --text "+shq(simS10Signup)+
				" --use "+shq("add a newsletter signup form to the footer of index.html, about.html and pricing.html")+
				" --why "+shq("a nice-to-have while the footers are open; not part of the ask")+
				" --tldr "+shq("A newsletter signup in every footer: one email field and a button.")+
				" --risks "+shq("the subscribe address is not set up yet"), 0)
		case role == "tool" && strings.Contains(low, "added as step"):
			return say(simS10Said)
		}
	case strings.Contains(all, simS16Request):
		writes := toolResults(req, "wrote the plan")
		switch {
		case first:
			return bashCall(req, simS16Plan, 0)
		case role == "tool" && strings.Contains(low, "imported"):
			return writeCall(req, map[string]any{"path": "$DUN_PLAN", "section": "1", "content": "## 1 [x] Settle the three blurbs from features.md\n" +
				"done when: the three blurbs are in the plan\n" +
				"account: Write once (a note is plain text, saved as you type); Find it in a year (search reads every note, tags and all); " +
				"Keep it yours (export everything, any time, as Markdown)."})
		case role == "tool" && strings.Contains(low, "wrote the plan") && writes == 1:
			return writeCall(req, map[string]any{"path": "$DUN_PLAN", "section": "2", "content": "## 2 [!] Pick the layout of features.html\n" +
				"reason: the person picks the layout\nblocked by: you\n" +
				"ask: features.html: a grid of three cards, or one long list?\n" +
				"options: a grid of three cards, one long list\nrecommend: a grid of three cards\n" +
				"why: three short blurbs read best side by side\n" +
				"done when: the person picked the layout"})
		case role == "tool" && strings.Contains(low, "wrote the plan") && writes >= 2:
			return say(simS16Said)
		}
	case strings.Contains(all, simS19Request):
		switch {
		case first:
			return bashCall(req, "dunctl propose --name 'deploy of the site' --text "+
				shq("Deploy ~/site as it is committed now: pricing.html is new, the rest is unchanged since the 2026-12-20 release.")+
				" --use "+shq("run ./deploy.sh, which builds ~/site and publishes it to lumen.example")+
				" --why "+shq("the pricing page is ready")+
				" --tldr "+shq("Publish ~/site with ./deploy.sh: the new pricing page goes live.")+
				" --risks "+shq("the deploy can fail; ./deploy.sh --rollback puts the 2026-12-20 release back"), 0)
		case role == "tool" && strings.Contains(low, "added as step"):
			return say(simS19Said)
		}
	}
	return "", "", "", false
}
