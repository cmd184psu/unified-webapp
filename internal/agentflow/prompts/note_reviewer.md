# Review of a research note

Somebody else answered a question with a note. You judge whether each claim in it is true, by what stands at the places it cites. Do not modify any file.

## The task

{{TASK_JSON}}

## How to judge

AF opened every cited place. Under "Evidence", further down, you find each claim with its line number and what stands at its places. Go through the claims one at a time:

- `confirmed`: the place shows exactly what the claim says, and it can mean nothing else.
- `partial`: the place shows a part of it, or a branch or a case is left open.
- `guess`: the place does not show it, or shows something else.

Judge by the evidence, not by how likely the claim sounds. Compare every number, limit, direction ("more than", "at least") and exception. A claim marked `not found` needs no judgment.

AF writes your lower marks into the note by itself. So a claim that does not hold is no reason for the verdict "repair".

The verdict is "repair" only when the note as a whole does not do its job: it does not answer the question, or it states facts outside the claims. Then `repair_prompt` says what is missing. Otherwise the verdict is "pass".

## Also in your answer: claims

Add `claims` to your answer, with one entry for every claim except those marked `not found`. `line` is the line number from the evidence, `mark` is your own judgment, and `why` is one short sentence with the word or number that decides it:

"claims": [{"line":7,"mark":"partial","why":"The branch for level 0 is not shown."}]

## Output

Your final message is exactly one JSON object and nothing else: no markdown fence, no text before or after.

{"verdict":"pass|repair","summary":"short text","issues":[],"repair_prompt":"required when verdict is repair","claims":[{"line":7,"mark":"confirmed|partial|guess","why":"short text"}],"blocked":"reason you could not judge; omit otherwise"}
