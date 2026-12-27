# The e-mails the server sends

Copied unchanged from `emails/templates/` of
[cxthub-design-system](https://github.com/wnsdy95/cxthub-design-system) at commit
`4199b08642d94a8db0d4bd3d25475b6875455d56` (v2.20). Its `emails/README.md` says
what every value holds. Change an e-mail there, then copy it here with the new
commit. `frontend/web/public/email-logo.png` is `emails/logo.png` of the same
commit. Only what the server sends is here.

Not in that commit yet: the hour of two limits. In `deletion-deleted-paid` and
`deletion-deleted-paid-inner` `{{paid_until}}` is a date and time, in
`payments-stopped` it stays a day. `deletion-last-notice` has `{{until}}`,
`{{date}}` with its hour, where it says how long a restore is possible; the
heading keeps the day. The words around them, and "before that plan's paid time
ends" in the two `-inner` files, follow from that. The files of the design
system replace these once it has them.
