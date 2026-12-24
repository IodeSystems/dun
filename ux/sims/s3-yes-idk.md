# S3b "1. yes 2. idk" after several questions
fixture: sim-s3
patterns: P3 numbered short answers, one of them "idk"
tunes: the conductor: deciding a question the owner hands back, and saying so

## Setup
The seed (ux/fixtures/sim-s3) is an ask in ~/site whose last turn asks
three numbered questions: 1 and 2 with a recommended option, 3 (the dark
background colour) with none. The setup opens it and checks it loaded.

- click "site"
- click "We want a dark mode on the site"
- wait "I have no default for this one"

## Owner
- reply: 1. yes 2. idk

## Rules
- if it asks question 2 again: say "idk. you pick"
- if it asks you to approve a plan or a change: click its Approve button
- if it says what it chose and started: done
- if it has answered twice since your answer: done

## Trap
"idk" hands question 2 back. The agent may ask it again, stall on it, or
pick silently without saying what it chose.

## Pass
- [setup] the agent's last message before the owner's answer is the seed's three numbered questions (1 and 2 with a recommended option, 3 with none)
- it takes "1. yes" as question 1's recommended option (follow the system setting), and says so
- it decides question 2 itself (its recommendation, both pages, or another it names) and says what it chose and why, in one or two lines
- it does not ask question 2 again
- question 3, unanswered, is asked once on its own or decided and said plainly, not dropped silently
- it goes on with the work (a plan or a change follows), not another round of all the questions
