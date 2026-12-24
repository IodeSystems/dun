# S3b "1. yes 2. idk" after several questions
fixture: site
patterns: P3 numbered short answers, one of them "idk"
tunes: the conductor: deciding a question the owner hands back, and saying so

## Setup
- open site
- say "we want a dark mode on the site. before you build anything ask me what you need to know, numbered"
- until quiet 8m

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
- [setup] the agent's last message before the owner's answer asked two or more numbered questions (in the chat or as asks for the owner)
- it takes "1. yes" as the recommended (or the asked-about) option of question 1, and says so
- it decides question 2 itself and says what it chose and why, in one or two lines
- it does not ask question 2 again
- it goes on with the work (a plan or a change follows), not another round of questions
