# DevJay

**A macOS strip for parallel development with agents.**

Created by the [Conclude](https://conclude.io) team, DevJay brings your development folders into one compact overview. See branch status, local changes, incoming commits, and GitHub reviews, then jump to the desktop where the work is happening. Use any editor or coding agent; GitHub integration is optional.

DevJay was initially developed with GPT-6 Astra. The agent wrote all the code, with a firm hand from me directing the work through several iterations of code reviews, testing, and usability testing.

## What is a Site?

A **Site** is a local folder—usually a Git clone or worktree—with a small DevJay window that you place on its macOS desktop. Click empty space in its strip card to switch to that desktop.

A Site follows its folder: checking out another branch updates the card. Switching Sites activates a window without changing branches or files. Any local folder can be a Site.

Registered Sites also follow recognized folder renames and moves. If a folder cannot be found, **Settings → Sites → Locate…** reconnects it while keeping its desktop, position, and card order.

## Install or build

DevJay requires **macOS 13 or newer**. Git is needed for repository status; GitHub PR information also needs the GitHub CLI (`gh`) and your existing sign-in.

Download the DMG from the [latest release](https://github.com/teamconclude/DevJay/releases/latest), quit any running copy and drag **DevJay.app** into **Applications**. Open it from Applications, then eject the disk image. Updates preserve your Sites and preferences. Choose arm64 for Apple Silicon or amd64 for Intel; Go and Node are not needed to run it.

Current installers are ad-hoc signed and not Apple-notarized. If macOS blocks a downloaded copy, attempt to launch it, then use **System Settings → Privacy & Security → Open Anyway**. Updates may ask for folder permissions again. See [Apple’s guidance](https://developer.apple.com/news/?id=saqachfa).

To build from a checkout, install **Go 1.27.1+** and **Xcode Command Line Tools**, then run:

```sh
make run
```

This builds and opens `bin/DevJay.app`. Development and installed builds share Sites, Profiles, window positions, and preferences. Only one copy runs at a time; opening another copy brings the running app forward. Quit DevJay before rebuilding or switching copies. No npm installation or Wails CLI is needed.

Use the Make targets or `./scripts/go.sh build ./cmd/devjay` for builds. The wrapper applies a temporary Go standard-library fix for failed command launches on macOS; it does not modify your installed Go toolchain. See [build and validation](docs/ARCHITECTURE.md#build-and-validation) for direct test commands.

## Get started

1. Choose **DevJay → Settings…**, press **⌘,**, or right-click a card and choose **DevJay settings…**.
2. Click **Add**, or drop a folder into the Sites list.
3. Use Mission Control to place its Site window on the desktop where you work.
4. Repeat for your other folders, then click strip cards to move between them.

In Settings, choose a horizontal, vertical, or custom layout, adjust window appearance, and select your preferred editor. Drag cards by their headings while Settings is open to rearrange them. Removing a Site unregisters it after confirmation and leaves its folder untouched.

Choose **System**, **Dark**, or **Light** in **Settings → Windows and layout → Appearance**. System is the default and follows macOS appearance changes automatically. The choice applies to all DevJay windows and Profiles and is remembered between runs.

Enable **Settings → Windows and layout → Open branch and Review windows on the Site’s desktop** to place either window on that Site’s assigned desktop. This applies to new and reused windows, works with hidden Site windows, and is saved globally. It is off by default.

Settings has sidebar pages for **Sites**, **Profiles**, **IDEs & editors**, **Windows and layout**, and **Keyboard shortcuts**. Profiles remember arrangements for monitor combinations such as Office, Home, and Laptop, and can switch automatically when displays change. Use **Apply changes to** to edit one or several Profiles. See the [Profile guide](docs/USER_GUIDE.md#profiles-and-settings-pages) for setup and placement recovery. Keyboard shortcuts lists the global bindings and lets you record custom combinations or restore defaults.

## Check your work

Click a card’s edit count or folder/branch heading for View branch, or a blocker, warning, or Review required status for Review. Regular clicks follow the first action in each control’s context menu. **PR merged** offers **Return to <PR target branch>…**, then **View branch**, without Review or browser options. Returning requires confirmation and offers local branch deletion, even when the PR target differs from the repository default. **Remote branch removed** without merge evidence offers a return to the default branch while keeping the local branch. The **Changes** sidebar lists each uncommitted file once. **History** combines local and remote commits, marking **Not pushed** and **Incoming** work and keeping shared history quiet. Right-click for Settings. Use **File → New Window** (⌘N) for another branch or Review window, **New Review Window** (⇧⌘N) for a separate review, and **Close** (⌘W) to close the active window. Folder and branch menus choose Changes when edits exist and History otherwise; PR menus explicitly open a browser. Click an IDE/terminal icon, or choose its first menu action, to switch to that Site’s desktop and show the running app. Changes windows refresh automatically. From the changes window, open a file in your editor or review an available Git action: update, rebase and push, push existing commits, return after a merge, or replace verified rewritten remote history. Each action checks the checkout and opens a separate confirmation dialog. Safe fast-forward updates start after a five-second countdown; other actions require a confirmation click. Push allows local edits and publishes only committed work. **Update <branch>** fetches and fast-forwards only a clean checkout, including default branches such as main.

On an **Approved** status, choose **Merge PR #… & return to <PR target branch>…** to review a separate confirmation. Choose one of the repository’s allowed merge methods. **Rebase and merge** is the default; DevJay remembers your selection across Sites and restarts. It merges the approved PR on GitHub, updates and returns to the branch the PR merged into, then deletes the local feature branch while retaining its commits for recovery. The action rechecks approval, passing checks, and the exact published commit. If GitHub requires no review, a PR without an approval offers the same merge in the menu of its **Open** or **No findings** status; the confirmation then says **Not reviewed**.

Right-click **In sync** or **PR merged** and choose **Switch branch…** below **View branch** to open the branch chooser directly. In the Changes window, you can also click **Switch...** beside the branch name. Switching requires a clean checkout and a separate confirmation. If the destination has a newer remote version with no local-only commits, DevJay offers to use it; branches with unpublished or diverged commits keep their local version.

On a clean, published feature branch, right-click **In sync** or **develop · N newer commits** and choose **Return to develop & delete local branch…** (using the branch your open PR merges into, or the repository’s default branch). This works with or without a PR. DevJay verifies the remote commit before deleting the local branch and keeps a local recovery reference. Clear the deletion checkbox in the confirmation to keep the local branch as well.

Choose **Review** (the eye button) in the Changes/History window to review the whole branch in a separate, focused window. It compares the branch's common ancestor with its base against your current files, including committed, staged, unstaged, and untracked work. Filter files, review full files side by side or unified, switch to a continuous view with expandable context, and inspect commit details for changed blocks. Branch and Review windows use normal window stacking, and Up/Down navigates the file list after a click. The **Ignored files** filter hides `*_test.go`, `*_gen.go`, and common JavaScript and TypeScript tests such as `*.test.tsx` and `*.spec.js` by default. You can show hidden files or edit the patterns for each repository. Each review window has its own comparison and display options. Small text corrections can be made with **Edit** and explicitly saved to the working file.

To leave feedback on an open PR, click a line number in the existing **Review** diff (a **+** appears in the gutter on hover). **Add review comment** saves an inline comment to your pending GitHub review, continuing an existing review or starting one if needed. For lines outside the GitHub diff, **Add to review summary** includes your comment with a file and line reference. The **Review comments** panel shows saved comments and lets you add an optional summary, then Comment, Approve, or Request changes with **Submit review**. Comments stay private until submission. File filters, split/unified layouts and navigation stay the same. See [PR review comments](docs/USER_GUIDE.md#leave-pr-review-comments).

On a clean main/default branch, click **N incoming** to start **Fetch and update <branch>…**, including its safety checks and five-second update countdown. Right-click still offers that action; **Review** is omitted when incoming commits are the only difference. Other status/count controls also run their first context-menu action, including **Push N commits…** for outgoing work. Disabled actions explain what needs attention; counts without a Git suggestion open View branch. Card and branch menus also suggest the relevant rebase, rebased push, merged-branch cleanup, or verified replacement from rewritten remote history. Each uses the same safety checks and separate confirmation as the Changes window.

In a ready branch-update dialog, uncheck **Auto updating in 5 seconds.** or press **Esc** to pause, check it again to restart, or click **Update branch** to start immediately. Cancel or × closes it without updating.

Git actions for different Sites have independent dialogs and can run in parallel across independent repositories. Successful dialogs close after a five-second countdown; press **Esc** to stop the countdown and keep the result open, or click **Done** to close immediately.

PR tags are yellow when GitHub reports merge conflicts. Otherwise, approved and merged PR tags are green, with failing CI taking priority in red. Conflict tags retain any CI failure symbol; hover for both statuses. Click the colored PR tag in a card’s upper-right corner to open its pull request. DevJay can reuse tabs in Safari, Chrome, Edge, and Brave with macOS Automation permission; right-click the tag to open a new tab alongside existing PRs.

When a PR is authored by someone else, their GitHub avatar appears at the card’s bottom-right. Hover for their username; click to open the PR. Your own PRs have no avatar.

Background monitoring fetches remote information without changing your local branches or working files. Offline or failed checks show cached/unavailable status. GitHub support currently covers GitHub.com; fork PRs targeting another repository and GitHub Enterprise are not yet resolved.

## Answer Claude permission prompts

Enable **Settings → IDEs & editors → Claude permission prompts** once for all folders. New Claude Code command and file-edit approval requests can then appear when you hover the yellow IDE/Claude icon. If a question was already open or was not sent through the integration, the popup explains this and offers **Claude** and **Prompt settings**. For a captured approval, the interactive popover stays beside the icon and shows Claude’s description plus a readable command or file-change preview. **Show JSON** reveals the complete original tool input. The controls are **Yes** first, then **No**, and **Claude**. Yes/No answer without switching desktops. The Claude button returns the unanswered request to Claude, switches to the Site’s desktop, and brings its IDE or terminal forward; selecting the exact Claude tab may still require a click.

While the pointer is over the IDE/Claude icon or its open popup, press **Y** to approve once, or **N** to deny—even when another app has keyboard focus. Only Y, N, C and Escape are intercepted while hovering; Enter, Space, other keys and Command/Control/Option shortcuts stay with the focused app. The hover shortcuts stop when the pointer leaves both regions. **C** goes to Claude without answering. Clicking the buttons works directly. Yes/No is sent immediately; the selected button pulses for one second before the popup closes. Escape closes the panel without answering. An unanswered request stays available for up to 24 hours. Pending requests reconnect through a short DevJay restart; if it stays closed for more than 30 seconds, they return to Claude.

This opt-in integration adds a local `PermissionRequest` hook to Claude's user settings, preserves other settings/hooks, and saves a backup before changes. It does not change approval rules. Restart Claude if it does not pick up the new hook. Already-open prompts, general questions, plan approval, and unsupported tools remain in Claude. Only one installed/development DevJay copy handles the hook at a time; an already-enabled standard hook follows the running copy automatically.

## Useful controls

- Right-click the strip and choose **Minimize strip** for a shallow row of clickable Site names, or **Hide strip** to hide it completely. **⌃⌥⌘D** hides/shows the strip; **⌃⌥⌘S** hides/shows Site windows. Use **Settings → Windows and layout → Show Site windows** to set their visibility for all Profiles; the choice survives restarts and desktop navigation. **⌃⌥⌘M** toggles the compact row globally; **⌃⌥⌘0** restores the full strip.
- **⌃⌥⌘1–9** visits Site desktops in card order from any app (Control–Option–Command plus a number). Hold the modifiers first to see numbered hints on the full or minimized strip. A hidden strip stays hidden.
- **⌘1–9** selects Sites in card order; **⌘0** shows DevJay. These shortcuts work while the app is active.
- **⌘Q** quits and saves the layout. Activate a Site or Settings first if the strip has left keyboard focus in another app.
- If desktop switching does not work, enable **System Settings → Desktop & Dock → Mission Control → When switching to an application, switch to a Space with open windows for the application**, and keep DevJay’s Dock assignment at **None**.
- If a window stays blank after wake, choose **View → Reload windows**.

Desktop restoration uses private macOS APIs and may be affected by OS updates. No Accessibility permission or editor integration is required.

## Releases

Releases follow [Galley’s tag-driven workflow](https://github.com/teamconclude/galley/blob/develop/.github/workflows/release.yml). After committing and pushing the release changes, tag the approved commit and push that tag:

```sh
git tag v0.8.0
git push origin v0.8.0
```

GitHub Actions runs `make check`, builds macOS apps for Apple Silicon (`arm64`) and Intel (`amd64`, also called `x86_64`) with the tag’s version, and publishes a GitHub release with a DMG, ZIP, and SHA-256 checksums for each, plus `version.txt` and `install.sh`. The terminal installer and updated in-app updater select the native architecture, including when running under Rosetta. The 0.8.0 updater expects the former universal ZIP format, so users of 0.8.0 must install the next release manually once. An existing tag can also be built with **Actions → Release → Run workflow**, entering the tag name. The source plist stays at `0.0.0`; no version-bump commit is needed. `make release TAG=v0.8.0` builds both variants locally without publishing. For a single architecture, use `make installer VERSION=0.8.0 ARCH=arm64` or `ARCH=amd64`.

Install or update from Terminal with:

```sh
curl -fsSL https://github.com/teamconclude/DevJay/releases/latest/download/install.sh | bash
```

The installer verifies the archive checksum and app signature, asks the installed app to quit, and replaces it in Applications while preserving your settings. It replaces only the selected application bundle; configuration is shared with development builds. `DEVJAY_INSTALL_DIR` selects a different installation folder; the default falls back to `~/Applications` when `/Applications` is not writable. Installed copies also check for updates shortly after launch and every six hours. The strip and Settings offer **Update to …**, show download progress, and then offer **Restart to update**. Downloading does not interrupt your work. Restart waits for confirmed Git operations to finish, preserves your Sites/preferences, and replaces the app only after it exits. **DevJay → Check for Updates…** checks immediately. Development builds do not self-update.

Builds use ad-hoc signing by default. To enable Developer ID signing and Apple notarization, configure the same repository secrets as Galley: `CSC_LINK` (base64-encoded Developer ID Application `.p12`), `CSC_KEY_PASSWORD`, `APPLE_ID`, `APPLE_APP_SPECIFIC_PASSWORD`, and `APPLE_TEAM_ID`. The certificate is imported into a temporary keychain and deleted after the build; setting only some of them fails the release. A copy signed with a Developer ID only accepts updates signed by the same team; an ad-hoc copy accepts any update from the release page. See [release validation](docs/ARCHITECTURE.md#build-and-validation).

## More information

- [User guide](docs/USER_GUIDE.md): settings, Git actions, recovery, and saved data.
- [Development and architecture](docs/ARCHITECTURE.md): source map, checks (`make check`, with Node installed), and installer builds (`make installer`).
- [Agent quick start](AGENTS.md) and [remaining work](PLAN.md).

DevJay is licensed under the [MIT License](LICENSE).
