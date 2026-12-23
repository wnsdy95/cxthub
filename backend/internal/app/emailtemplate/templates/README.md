# The e-mails the server sends

Copied unchanged from `emails/templates/` of
[cxthub-design-system](https://github.com/wnsdy95/cxthub-design-system) at commit
`10cd411df9113b368c669585cf17f72474ac6b18` (v2.15). Its `emails/README.md` says
what every value holds. Change an e-mail there, then copy it here with the new
commit. `frontend/web/public/email-logo.png` is `emails/logo.png` of the same
commit. Only what the server sends is here.

Not in that commit yet: `deletion-deleted-inner`, `deletion-deleted-paid-inner`,
`github-team-joined`, `github-teams-unreadable` and `access-lost-github`. Their
words were agreed for the server first, from the parts of the design. The files
of the design system replace them once it has them. The two `-inner` ones are
`deletion-deleted` and `deletion-deleted-paid` with one paragraph more, sent when
something in what was deleted has a paid plan that can still go on; `{{inner}}`
is "repository", "organization" or "organization or repository".
