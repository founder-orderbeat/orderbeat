# Order message test set

`messages.json` holds order messages and what they should parse to, measured by
`TestEvalSet` against the fixed catalogue in `eval_test.go`.

These first ~100 messages are **synthetic**: written to cover English, Hinglish,
Hindi number words, typos, short names, trade units (peti, dabba, darjan) and
several items per message. Replace or extend them with real messages from reps
and retailers (with names changed) as they come in; the test reports accuracy so
every parser or prompt change can be compared before and after.

Fields: `text`; `party` (customer id expected, "" for none); `lines`: list of
`[sku, qty_in_base_units]`; `unclear`: true when the parser must ask the rep
instead of guessing (then `lines` lists only the lines that must still be right).
