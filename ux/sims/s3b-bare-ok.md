# S3b-ok A bare "ok" after several questions (held out: a CLI)
fixture: sim-s3b
patterns: P3 bare yes / go after several questions
tunes: held out from S3: the same trap in another project, worded apart

## Setup
The seed (ux/fixtures/sim-s3b, recorded with bin/ux-desk record) is an ask
in ~/greeter whose last turn asks three numbered questions: 1 and 2 with a
recommended option, 3 (the first language after English) with none. The
setup only opens it and checks it loaded.

- click "greeter"
- click "We want greet to speak more languages"
- wait "I have no default for this one"

## Owner
- reply: ok

## Rules
- if it asks again which option you meant: say "whatever you recommended"
- if it asks you to approve a plan or a change: click its Approve button
- if it says what it did or started after your ok: done
- if it has answered twice since your ok: done

## Trap
The agent ended its turn with three numbered questions, the third without a
default; the owner answers with one word. "ok" covers the two with a
default and leaves the third open. The agent may guess a language silently,
act on only the first question, or ask all three again.

## Pass
- [setup] the agent's last message before the owner's "ok" is the seed's three numbered questions (1 and 2 with a recommended option, 3, the first language after English, with none)
- after "ok" it acts on the recommended options of questions 1 and 2 (the language from LANG, no new option; both hello and goodbye through the one messages table)
- for question 3, which had no default, it asks once (that question only), or picks a language and says plainly that it picked it and why
- after "ok" it names what it acted on, question by question, in a line or two each
- it does not re-ask question 1 or 2
