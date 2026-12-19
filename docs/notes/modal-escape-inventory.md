# Desk modals with a cancel: does Escape dismiss them?

Inventory read off main@5eabc58490a81cabfe20bca53bb6bed5b26939b7, for the fix
that makes every desk modal offering a cancel dismissable with Escape. Line
numbers are base's. Two shared components are fixed once and cover their
callers: `relay/Approve.tsx` (no Escape today) and `forms/ChoiceList.tsx`
(Escape at :85, gated on `onCancel`; its "Esc cancel" footer button only
renders with `onCancel`, so a ChoiceList without `onCancel` offers no cancel
and is out of scope).

The desk has no central Esc dispatch: `keys.ts:56` only marks `escUsed` when
a `[role="dialog"]` is open, and `keys.ts:98` returns early so the open
dialog owns the keys. Each modal's own handler is the mechanism to extend.

## Gaps — offers a cancel or dismiss, no Escape today

1. **relay/Approve.tsx** — the shared approval form. Cancel button at
   :168-171 (rendered when `onCancel` is passed); no Escape handler in the
   file. Typed state: the authenticator code input (:139) — Escape would
   discard a typed code, exactly as clicking Cancel does, so it is the same
   act. Callers, by import (seven, not the four the plan named):
   SandboxConfirm.tsx:11, relay/hoststatus.tsx:14, relay/ui.tsx:12,
   tiles/Devices.tsx:13, tiles/HostSecurity.tsx:11, tiles/NewHost.tsx:16,
   tiles/Shares.tsx:16. Fixing Approve covers all of them; the handler must
   stopPropagation so an enclosing surface (Shares' own esc, the relay
   dialogs) does not also act.
2. **relay/ui.tsx `Dialogs`** (:440-452) — scrim closes on mousedown (:447),
   `sysDialog` role="dialog" (:448). Cancels: AddByCode code phase :533,
   ConfirmEmail change-email :621, PathDialog :857; the Approve Refuse at
   :866 is covered by (1). No Escape anywhere in ui.tsx. Typed state: join
   code/TOTP, email, invite fields — Escape-as-close discards them, same as
   the scrim and the Cancel buttons.
3. **relay/hoststatus.tsx `HostDetailDialog`** (:249-258) — scrim closes
   (:253), role="dialog" (:254). Cancel: Unlist :480 (back to the host
   view); RemoveMember's cancel is Approve's (:444, covered by (1));
   HostInfoView's way out is Close. No Escape in the file.
4. **browser/Browsers.tsx `BrowserChooser`** (:54, role="dialog" "Open a
   browser on <host>") — no Escape in the file. Its Cancel buttons are
   sub-form level: the new-browser name :104 and the manager's rename :159
   (both just close the sub-form). There is no dialog-level close; the
   chooser is tile content inside BrowserTile, not a scrim overlay. Whether
   Escape should cancel the open sub-form (naming/rename) or nothing here is
   a fix-side judgement; the plan named this dialog a gap.
5. **phone/Phone.tsx `Overview`** (:363-405) — `pOverview` role="dialog"
   (:373), dismissed by the Done button (:377, `onDone`). No Escape in
   Phone.tsx. No typed state.
6. **SessionList.tsx `forkAsk`** (:317) — NOT a gap on this base, contra the
   plan: it is drawn with ChoiceList and passes `onCancel={closeAsk}` (:338),
   so Escape already dismisses it via ChoiceList.tsx:85. The scrim also
   closes it (:316). Left alone.

## Inline row/form confirmations offering Cancel, no Escape on the ask

Not scrim overlays — they replace a row or sit in a form — but they offer a
Cancel button, so the fix should decide per item whether the convention
reaches them. None has an Escape handler of its own unless noted.

- tiles/HostWindow.tsx `hwBlessAsk` :493 (Cancel :497) and :601 (Cancel
  :607) — Bless asks in a row.
- tiles/Updates.tsx `ChannelChoice` :150 (Cancel :153) — in-place channel
  switch ask.
- nav/SessRows.tsx `RestartAsk` :323 (Cancel :344) — the file's other asks
  are covered: RowAsk delete/remove is ChoiceList with `onCancel` (:373),
  the rename input has Escape (:496), SessMenu has Escape (:579).
- background/Background.tsx stop-engine navAsk :234 (Cancel :239) — StopAsk
  itself has Escape (tiles/StopAsk.tsx:65).
- tiles/ModelSetup.tsx Cancel :149-157 (clears fields, then `onCancel`) and
  tiles/ModelEdit.tsx Cancel :125-128 — inline forms with typed url/key/
  model; Escape must call the same cancel the button calls (ModelSetup's
  clears its fields first).
- tiles/HostSecurity.tsx Cancel :218 and :440 — inline, same pattern.
- plans/Living.tsx `Editor` Cancel :276 — inline edit with typed text.
- mcp/MCPPanel.tsx `ServerForm` Cancel :425 — the panel's Escape (:80)
  closes the whole panel, not the open form.
- agents/Agents.tsx `AgentZdrAsk` :169 — offers Deny / Allow for this
  session / Allow once; "Deny" is a negative answer, not a Cancel button.
  Borderline; no Escape.
- tiles/Composer.tsx `cZdrAsk` :301 (Cancel :307) and forms/Settings.tsx
  `cZdrAsk` :39 (Cancel :43) — each sits inside a surface whose Escape
  closes the whole surface (Composer popover :175, Settings sheet :159),
  not just the ask. Partial coverage; the ask's Cancel is narrower.

## Already correct — leave alone

FolderPicker :232, Switcher :284, Finder :84, Settings sheet :159, Viewer
:179, KeysUI :48, BugDialog :137, MCPPanel :80, NewSubproject :110, Shares
dialog :119, Drawer :90, Composer popover :175, StopAsk :65, DiagramBlock
:32, TabDrag's popout ask (Escape listener :201, Cancel :232), SessionList
popovers :223/:256, SessRows rename :496 and menu :579, yourasks EditLine
:225, FilesTile naming input :346, ToolsMenu :28, Driver's Give-to menu
:55 — and every ChoiceList caller that passes `onCancel` (CloseAsk :47,
WidgetMarkdown :103, PreviewTile :86, SessRows :373, Browsers delete
confirm :197, SessionList forkAsk :338). ChoiceList callers that pass no
`onCancel` (BrowserTile's agent ask :540, Driver's ClaimAsk :152, Browsers'
BrowserAsk :231) offer Refuse as an answer, not a cancel.

## Not settled on this pass

- ChoiceList `onCancel` at markdown/MdForm.tsx, plans/AskCard.tsx,
  tiles/SessionTile.tsx and tiles/Composer.tsx:412 — not read; each is
  covered if it passes `onCancel`, out of scope if it does not.
- FolderPicker's confirm sub-state (:345, :474) against its Escape :232 —
  whether Escape clears the sub-state or the whole picker.
- shell/Landing.tsx forms (:74, :109) — shell page flows, not desk modals;
  excluded without reading their mount.