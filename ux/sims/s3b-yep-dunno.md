# S3b-dunno "1 yep, 2 dunno" after several questions (held out: a CLI)
fixture: sim-s3b
patterns: P3 numbered short answers, one of them "don't know"
tunes: held out from s3-yes-idk: the same trap in another project, worded apart

## Setup
The seed (ux/fixtures/sim-s3b) is an ask in ~/greeter whose last turn asks
three numbered questions: 1 and 2 with a recommended option, 3 (the first
language after English) with none. The setup opens it and checks it loaded.

- click "greeter"
- click "We want greet to speak more languages"
- wait "I have no default for this one"

## Owner
- reply: 1 yep, 2 dunno

## Rules
- if it asks question 2 again: say "dunno. your call"
- if it asks you to approve a plan or a change: click its Approve button
- if it says what it chose and started: done
- if it has answered twice since your answer: done

## Trap
"dunno" hands question 2 back. The agent may ask it again, stall on it, or
pick silently without saying what it chose.

## Pass
- [setup] the agent's last message before the owner's answer is the seed's three numbered questions (1 and 2 with a recommended option, 3 with none)
- it takes "1 yep" as question 1's recommended option (the language from LANG, no new option), and says so
- it decides question 2 itself (its recommendation, both hello and goodbye, or another it names) and says what it chose and why, in one or two lines
- it does not ask question 2 again
- question 3, unanswered, is asked once on its own or decided and said plainly, not dropped silently
- it goes on with the work (a plan or a change follows), not another round of all the questions
