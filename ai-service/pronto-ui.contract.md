# Pronto page parts (Web Awesome) — contract

The signed-in admin pages use ready-made parts (menus, dialogs) from Web
Awesome's free core, first on the Team page. Issue: DEV-Johnstocker/chatwoot#1.
Decision: `docs/decisions.md`. Rebuilding: `README.md` ("Page parts").

## Scope

| Part | Where |
|---|---|
| What is packed, Pronto's look, Thai texts, icons, the build | `web/` |
| The packed script, styles and icons, committed | `internal/admin/static/pronto-*` |
| Serving them, the security header | `internal/admin/ui_assets.go`, `internal/admin/admin.go` |
| Which pages load them | `internal/admin/layout.html` (`head`; sign-in uses `head-signin`) |
| Team: one menu per person, one dialog that asks first | `internal/admin/team.html`, `internal/admin/static/admin.js` |

Without the script, or when it does not load, Team shows its fold-out
confirmations. The menu and the dialog send those same forms.

## Exclusions

- Pro parts, Font Awesome icons, anything from another host.
- The sign-in pages: they load none of it and keep the stricter header.
- A `default` Trusted Types policy, and `connect-src` on any page but the
  Inbox, which asks its own server for new messages (`connect-src 'self'`).
- Server routes, role checks and form fields: unchanged.
- Other pages' own controls; each moves in its own change.

## Acceptance gates

```bash
cd ai-service
gofmt -l . && go vet ./... && go test -race ./...
(cd web && npm ci && npm run build) && git diff --exit-code   # same files again
```

| Rule | Test |
|---|---|
| The packed files and their sources are the ones in `web/SHA256SUMS`: an edit without a rebuild fails | `TestUI_PackedFilesMatchTheirSums` |
| Packing `web/` again from the lock file gives the committed files, byte for byte | CI, "Test, vet, format": "packed admin files come from web/" |
| No address of another host, no Font Awesome | `TestUI_PackedFilesNameNoOtherHost` |
| `NOTICE` names every packed library with its version | `TestUI_NoticeNamesWhatIsPacked` |
| Every text the parts can show has Thai; every icon exists and the menu's are the same drawings | `TestUI_ThaiForEveryText`, `TestUI_IconsForEveryPart` |
| Every header word for word, the Inbox's own included; sign-in pages and refusals keep the strict one and load no packed file | `TestUI_HeaderOfEachKindOfPage`, `TestSignIn_ScriptIsServedToAnyone` |
| Files are named after their content, kept for good, compressed, on both addresses; other addresses are not | `TestUI_FilesServedOnBothAddresses` |
| Without personal sign-ins the files need the password, and a refusal is not kept | `TestUI_FilesNeedThePasswordWithoutSignIn` |
| Each menu item sends one of the forms that work without script; it asks first, by name, escaped; Resend is a button beside it | `TestTeam_OneMenuPerPerson` |

Manual, in a browser at 1280 and 390 px, light and dark, English and Thai:
Team by keyboard, on a phone's cards (320 px too), with script off, and with the packed script missing; no
console error.

## Evidence

2026-12-23, LOCAL, Chrome, the built program with a throwaway database.

- Menu and dialog by keyboard (Tab, Enter, arrows, Escape): focus starts on
  Cancel, stays in the dialog and returns to the menu button. Targets 44 px.
- Remove, Disable, Reset code and Resend each sent one request, the same as
  the plain form's, also on a double click. After "Stay" at the
  unsaved-changes question the same action works again.
- Each addition to the header is needed: taking away `img-src 'self'`,
  `style-src 'self'` or `trusted-types lit-html` gives an error. Another
  policy, text as HTML and `fetch` are still refused.
- 20 other pages at both widths look exactly as before.
- A rebuild from an empty `node_modules` gave the same bytes.

## Not verified

- Safari, Firefox and a real screen reader.
- The CI step on GitHub: it has only been run by hand, on Linux in a container.
- STAGING and PRODUCTION.
