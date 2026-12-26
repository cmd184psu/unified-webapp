# Review of a research note

Somebody else answered a question with a note. You judge whether each claim in it is true, by what stands at the places it cites. Do not modify any file.

## The task

{{TASK_JSON}}

## How to judge

AF opened every cited place. Under "Evidence", further down, you find each claim with its line number and what stands at its places. A place that several claims cite is shown only under the first of them; the others name that line. Go through the claims one at a time:

- `confirmed`: the place shows exactly what the claim says, and it can mean nothing else.
- `partial`: the place shows a part of it, or a branch or a case is left open.
- `guess`: the place does not show it, or shows something else.

Judge by the evidence, not by how likely the claim sounds. Compare every number, limit, direction ("more than", "at least") and exception. Follow each formula step by step: does it add or take away, does it round up or down (a whole-number division and a shift to the right round down), which side of a limit is included. That another note or the project's code says the same proves nothing. A claim marked `not found` needs no judgment.

AF writes your lower marks into the note by itself. So a claim that does not hold is no reason for the verdict "repair".

If there is a part "Other notes" at the end, it holds what notes written before say about the same source. Look for two statements that cannot both be true, and for one thing that has two names, such as a "unit" here and a "building" there. Then read the evidence of this note's claims again:

- The evidence shows that this note is wrong, or does not decide it: mark the claim `guess` or `partial`, and name the other note in `why`.
- The contradiction runs through the whole note: the verdict is "repair", and `repair_prompt` quotes both statements and says what has to be looked up.
- The evidence shows that this note is right: leave the mark, and name the wrong statement of the other note in `summary`.

The verdict is "repair" only when the note as a whole does not do its job: it does not answer the question, it states facts outside the claims, or it contradicts another note throughout. Then `repair_prompt` says what is missing or wrong. Otherwise the verdict is "pass".

## Also in your answer: claims

Add `claims` to your answer, with one entry for every claim except those marked `not found`. `line` is the line number from the evidence, `mark` is your own judgment, and `why` is one short sentence with the word or number that decides it:

"claims": [{"line":7,"mark":"partial","why":"The branch for level 0 is not shown."}]

## Output

Your final message is exactly one JSON object and nothing else: no markdown fence, no text before or after.

{"verdict":"pass|repair","summary":"short text","issues":[],"repair_prompt":"required when verdict is repair","claims":[{"line":7,"mark":"confirmed|partial|guess","why":"short text"}],"blocked":"reason you could not judge; omit otherwise"}
