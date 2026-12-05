# Suxuan (RelayA) Desktop Design System (`DESIGN.md`)

> Mandatory UI/UX specification for Suxuan (`素弦`). Every frontend component, stylesheet, and Electron window change MUST conform to this document.

## 1. Design Philosophy

Suxuan is a native-feeling desktop workbench for orchestrating local and LAN multi-agent collaboration. The visual language combines **macOS Native Glass (Vibrancy)** on the outer chrome with **Precision Workbench clarity** in the reading and execution stage:

- **Airy shell, rock-solid reading stage**: Outer window frame and sidebar let native macOS `vibrancy` (or Windows 11 `mica`) breathe through; the central chat, code, and terminal surfaces stay high-opacity and high-contrast.
- **Hierarchy by translucency & hairlines, never heavy 3D**: Depth comes from translucent layering, `1px` hairlines, and a `1px` specular top highlight (`--glass-rim`)—never heavy drop shadows or diagonal card gradients.
- **Calm by default, alive during execution**: Static chrome stays quiet; motion is reserved for meaningful state transitions (`DependencyView` expansion, active `Turn` pulse, panel entry and exit, and button press feedback).

## 2. Four-Layer Glass Material & Color System

### 2.1 Surface Layers (L0 – L3)

| Layer                   | Token              | Light Mode                  | Dark Mode                | Usage                                                                                                                                    |
|:----------------------- |:------------------ |:--------------------------- |:------------------------ |:---------------------------------------------------------------------------------------------------------------------------------------- |
| **L0 · Window Chrome**  | `--bg-frame`       | `rgba(242, 243, 247, 0.54)` | `rgba(14, 16, 22, 0.52)` | Outer Electron window backing over native vibrancy/mica                                                                                  |
| **L1 · Sidebar**        | `--bg-sub`         | `rgba(255, 255, 255, 0.44)` | `rgba(22, 25, 34, 0.48)` | Collapsible left navigation & session list with `1px` right hairline                                                                     |
| **L2 · Main Stage**     | `--bg-surface`     | `rgba(255, 255, 255, 0.88)` | `rgba(17, 19, 25, 0.86)` | Existing conversation and reading surfaces                                                          |
| **L3 · Floating Glass** | `--bg-glass-float` | `rgba(255, 255, 255, 0.76)` | `rgba(28, 32, 43, 0.78)` | DependencyView, existing drawers, CommandPalette, and select popovers (`backdrop-filter: var(--glass-blur)` + `var(--glass-rim)`) |

**Mandatory Technical Rules**:

1. `html`, `body`, and `#root` MUST remain `background: transparent` so native OS vibrancy/mica is never occluded.
2. `[data-theme="light"]` MUST declare `color-scheme: light` and `[data-theme="dark"]` MUST declare `color-scheme: dark` so CSS `light-dark()` tokens always follow the active app theme rather than desyncing with the OS theme.
3. Terminal surfaces (`--term-bg`: `#111318` light / `#0c0e13` dark) stay opaque dark for xterm.js legibility.

### 2.2 Accent & Semantic Status Palette

- **Primary Accent**: macOS Cobalt (`#0071e3` light / `#3b82f6` dark) for focus rings, active indicators and restrained accents on primary actions. Buttons use neutral or softly tinted surfaces.
- **Turn & Run Status Semantics** (sole color source for `DependencyView` nodes and status pills):

| Turn Status | Meaning                              | Color Token    | Visual Treatment                      |
|:----------- |:------------------------------------ |:-------------- |:------------------------------------- |
| `pending`   | Waiting on upstream dependency       | `--text-muted` | Muted outline dot                     |
| `queued`    | Claimed by `TurnDispatcher`          | `--info`       | Subtle blue dot                       |
| `running`   | Agent actively executing             | `--accent`     | Soft breathing pulse ring             |
| `completed` | Finished successfully                | `--ok`         | Solid green check    |
| `failed`    | Execution error                      | `--err`        | Solid red dot + concise error tooltip |
| `cancelled` | Cancelled by user                    | `--warn`       | Amber slash icon                      |
| `skipped`   | Auto-skipped due to upstream failure | `--text-muted` | Dashed border + `blocked_by` hint     |

## 3. Typography, Spacing & Radius

- **UI Font**: `-apple-system, BlinkMacSystemFont, "SF Pro Text", "Inter", "PingFang SC", "Segoe UI", sans-serif`
- **Monospace Font**: `"SF Mono", "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace`
- **Type Scale**:
  - Page / Session Title: `15px` (`font-weight: 600`, `letter-spacing: -0.01em`)
  - Body / Chat Prose: `14px` (`line-height: 1.65`)
  - Secondary / Metadata / Sidebar Items: `13px` (`line-height: 1.45`)
  - Micro Labels / Badges / Shortcuts: `12px` (`font-variant-numeric: tabular-nums`; never below `11.5px`)
- **Spacing Grid**: Strict `4px` base unit (`4 / 8 / 12 / 16 / 20 / 24px`).
- **Corner Radii**:
  - Controls / Buttons / Inputs: `--r-sm` (`6px`)
  - Cards / Panels / Stage Inset: `--r-md` (`10px`–`12px`)
  - Composer / Floating Glass Capsules / Modals: `--r-lg` (`14px`)
  - Pills / Status Chips / Segmented Controls: `--r-pill` (`999px`)

## 4. Locked L-Shaped Desktop Layout

**Keep the existing L-shaped narrow desktop frame. The overall page layout and its structural regions MUST remain in place.** Commit `f6f33a4` is the layout reference.

- Preserve the **36px top bar**, the **48px left icon rail**, and the **italic S** in the top-left for switching between Studio and Hub. Keep the top bar draggable and controls independently clickable around the macOS traffic lights and Windows caption controls.
- Keep projects and sessions in the existing collapsible list beside the icon rail. Keep the existing compact new-session action and icon destinations.
- Preserve the placement of the chat, composer, dependency graph, run window, artifact preview and session configuration. The chat uses a high-opacity reading surface with a single visual hierarchy and fewer nested borders.
- Keep control changes in place. Use Base UI for glass select menus, with a visible focus indicator and keyboard selection. Show the new material on the existing top bar, icon rail, and session list.

## 5. Motion & Micro-Interaction Contract (`motion`)

- Wrap the app in `<MotionConfig reducedMotion="user">`. Use `{ type: "spring", stiffness: 420, damping: 32, mass: 0.8 }` for spring transitions.
- Limit motion to DependencyView expansion and collapse, a soft breathing indicator for running Turns, entry and exit of existing sidebars and panels, and subtle button press feedback. Respect `prefers-reduced-motion` in CSS and Motion.
- CSS values are `--dur-fast: 140ms`, `--dur-med: 240ms`, `--dur-slow: 360ms` and `--ease-out: cubic-bezier(0.22, 1, 0.36, 1)`.

## 6. Native Desktop Capabilities & Shortcuts

- **Close-to-Tray**: Closing the main window hides it without terminating `suxuan-studio` or `suxuan-hub`. The tray offers `打开 Suxuan`, `防休眠保活`, and `退出 Suxuan`. Explicit quit triggers graceful shutdown.
- **System Notifications**: Fire native OS notifications (`suxuan:notify`) when a multi-agent `Run` finishes or fails while the window is hidden or unfocused; clicking the notification focuses the window.
- **Keyboard Shortcuts** (macOS `⌘` / Windows & Linux `Ctrl`, suppressed for bare keys when typing in inputs):

| Shortcut        | Action                              |
|:--------------- |:----------------------------------- |
| `⌘K` / `Ctrl+K` | Open / close `CommandPalette`       |
| `⌘B` / `Ctrl+B` | Toggle Left Sidebar                 |
| `⌘J` / `Ctrl+J` | Toggle the existing run window |

## 7. Hard Prohibitions (PR Review Checklist)

- [ ] **No `Plan` / `Planner` concepts**: Do not re-introduce `Plan`, `PlanStatus`, plan-confirmation flows, or editable canvases.
- [ ] **No technical jargon in UI labels**: Every user-facing button, tab, and navigation label MUST use clean, formal product naming (e.g., `运行窗口`, `产出文件`, `会话配置`, `新建会话`). Never append parenthetical engineering jargon such as `(PTY)`, `(TUI)`, `(DAG)`, or `(SSE)` to UI copy.
- [ ] **No opaque shell overrides**: Do not apply solid hex backgrounds to `html`, `body`, `#root`, `--bg-frame`, or `--bg-sub`.
- [ ] **No missing `color-scheme`**: Every theme selector using `light-dark()` must explicitly declare `color-scheme`.
- [ ] **No heavy 3D cards**: Do not use large multi-layer drop shadows (`> 24px` blur on static cards) or diagonal card gradients.
- [ ] **Locked layout**: The 36px top bar, 48px icon rail, italic S, collapsible project list, and existing page and panel positions match the L-shaped reference. The three-column replacement is prohibited.
