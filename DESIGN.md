# Suxuan (RelayA) Desktop Design System (`DESIGN.md`)

> Mandatory UI/UX specification for Suxuan (`素弦`). Every frontend component, stylesheet, and Electron window change MUST conform to this document. Approved design reference: [docs/designs/2026-12-05-aurora-glass-redesign.md](docs/designs/2026-12-05-aurora-glass-redesign.md) and interactive prototype [prototype.html](docs/assets/designs/2026-12-05-aurora-glass-redesign/prototype.html).

## 1. Design Philosophy

Suxuan is a native-feeling macOS desktop workbench for orchestrating local multi-agent collaboration (**Studio**) and LAN cross-machine delegation (**Hub**). The visual language is **Zero-Plastic Aurora Liquid Glass**:

- **Optically thin glass, never candy plastic**: Translucent L-shaped window chrome (`backdrop-filter: blur(28px) saturate(170%)`) refracts a whisper-soft ambient aurora gradient (`Studio`: cool cobalt/violet/teal; `Hub`: refined indigo/rose/sky) without glossy plastic blobs or heavy drop shadows.
- **Hierarchy by translucency, hairlines & specular rims**: Depth comes from translucent L0–L3 layering, `1px` low-opacity hairlines, and crisp `0.5px`–`1px` top specular highlights (`--glass-rim`).
- **Balanced spatial density**: Eliminate cramped toolbars and wasted wide-screen blank voids. Reading columns stay centered (`740px` in Studio chat, `760px` in Hub task detail, `720px` in New Session); card grids use responsive `auto-fit` tracks to avoid orphaned rows.
- **Calm by default, alive during execution**: Static chrome stays quiet; motion is reserved for meaningful state transitions (spring press feedback, `DependencyView` expansion, flowing active edges, breathing running Turn indicators, panel enter/exit, and draggable split resizing).

## 2. Four-Layer Glass Material & Color System

### 2.1 Surface Layers (L0 – L3)

| Layer | Token | Light Mode | Dark Mode | Usage |
| :--- | :--- | :--- | :--- | :--- |
| **L0 · Window Chrome** | `--bg-frame` | `rgba(242, 244, 250, 0.72)` | `rgba(16, 19, 27, 0.72)` | Outer L-shaped top bar and 44px icon rail over native vibrancy/mica + subtle ambient aurora |
| **L1 · Sidebar / List** | `--bg-sub` | `rgba(246, 248, 252, 0.88)` | `rgba(20, 23, 33, 0.66)` | Collapsible Studio project pane (`212px`), Hub task list (`320px`), and settings nav with `1px` right hairline |
| **L2 · Main Stage** | `--bg-surface` | `#fafbfd` | `rgba(18, 21, 30, 0.88)` | High-legibility conversation, detail, and reading surfaces |
| **L3 · Floating Glass** | `--bg-glass-float` | `rgba(250, 252, 255, 0.92)` | `rgba(24, 28, 40, 0.86)` | DependencyView, composer, drawers, modals, CommandPalette, and Base UI glass popovers |

**Mandatory Technical Rules**:

1. `html`, `body`, and `#root` MUST remain `background: transparent` so native OS vibrancy/mica is never occluded.
2. `[data-theme="light"]` MUST declare `color-scheme: light` and `[data-theme="dark"]` MUST declare `color-scheme: dark` so CSS `light-dark()` tokens always follow the active app theme.
3. Terminal surfaces (`--term-bg`: `rgba(15, 18, 26, 0.96)` light / `rgba(11, 13, 19, 0.96)` dark) stay high-contrast dark for xterm.js legibility.

### 2.2 Accent & Semantic Status Palette

- **Primary Accent**: Refined macOS Cobalt (`#0a66e6` light / `#3b8bff` dark) for primary CTAs (anodized vertical micro-gradient with top specular highlight, zero candy glow), focus rings, active rail bars, and running state emphasis.
- **Turn & Run Status Semantics** (sole color source for `DependencyView` nodes and status pills):

| Turn Status | Meaning | Color Token | Visual Treatment |
| :--- | :--- | :--- | :--- |
| `pending` | Waiting on upstream dependency | `--text-muted` | Muted outline dot |
| `queued` | Claimed by `TurnDispatcher` | `--info` | Subtle blue indicator |
| `running` | Agent actively executing | `--accent` | Soft breathing pulse ring + animated edge flow |
| `completed` | Finished successfully | `--ok` | Solid green check |
| `failed` | Execution error | `--err` | Solid red dot + concise error tooltip |
| `cancelled` | Cancelled by user | `--warn` | Amber slash indicator |
| `skipped` | Auto-skipped due to upstream failure | `--text-muted` | Dashed border + `blocked_by` hint |

## 3. Typography, Spacing & Radius

- **UI Font**: `-apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Inter", "Segoe UI", sans-serif`
- **Monospace Font**: `"SF Mono", "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace`
- **Type Scale**:
  - Page / Session Title: `15.5px` (`font-weight: 600`, `letter-spacing: -0.015em`)
  - Body / Chat Prose: `13.5px`–`14px` (`line-height: 1.65`)
  - Secondary / Metadata / Sidebar Items: `12.5px`–`13px` (`line-height: 1.45`)
  - Micro Labels / Badges / Shortcuts: `11.5px`–`12px` (`font-variant-numeric: tabular-nums`)
- **Corner Radii**:
  - Compact Controls / Buttons / Inputs: `--r-xs` (`5px`) / `--r-sm` (`7px`)
  - Cards / Workspace Card / Panels: `--r-md` (`10px`)
  - Composer / Modals / Floating Glass Capsules: `--r-lg` (`13px`)
  - Pills / Status Chips / Segmented Controls: `--r-pill` (`999px`)

## 4. Refined L-Shaped Desktop Layout

Keep the native L-shaped desktop frame with tightened, balanced macOS proportions:

- **38px top bar** (`top-frame`) and **44px left icon rail** (`left-rail`) form one continuous translucent L-frame wrapping the rounded inset `.workspace-card` (`6px` outer right/bottom margin, seamless `1px` internal hairlines).
- Preserve the **italic `S`** top-left space switcher between Studio and Hub (elevated anodized glass tile in Studio; cobalt-highlighted tile with dual-node emblem in Hub).
- Keep the collapsible **212px project & session sidebar** beside the rail on Studio pages, automatically hidden on Hub/Agents/Monitor/Settings pages.
- **Studio Composer**: Remove the unscheduled delivery-mode dropdown; provide a clean **attachment (paperclip) trigger** supporting local file selection and drag-and-drop with removable attachment chips alongside quick `@Agent` mention chips and primary Send button.
- **Docked Run Window**: Seamlessly split on the right of the Studio chat column with an interactive drag splitter (`SplitDivider`).

## 5. Motion & Micro-Interaction Contract (`motion`)

- Wrap the app in `<MotionConfig reducedMotion="user">`. Use `{ type: "spring", stiffness: 420, damping: 32, mass: 0.8 }` for spring transitions.
- Never use `transition: all`; specify explicit compositor-friendly properties (`transform`, `opacity`, `background-color`, `border-color`, `box-shadow`).
- CSS values: `--dur-fast: 130ms`, `--dur-med: 220ms`, `--dur-slow: 340ms`, `--ease-out: cubic-bezier(0.22, 1, 0.36, 1)`.
- Respect `prefers-reduced-motion` across all CSS transitions, keyframe pulses, edge flow animations, and Motion components.

## 6. Native Desktop Capabilities & Shortcuts

- **Close-to-Tray**: Closing the main window hides it without terminating `suxuan-studio` or `suxuan-hub`.
- **System Notifications**: Fire native OS notifications (`suxuan:notify`) when a multi-agent `Run` finishes or fails while hidden or unfocused.
- **Keyboard Shortcuts**:

| Shortcut | Action |
| :--- | :--- |
| `⌘K` / `Ctrl+K` | Open / close `CommandPalette` |
| `⌘B` / `Ctrl+B` | Toggle Left Project Sidebar (Studio) |
| `⌘J` / `Ctrl+J` | Toggle Run Window |

## 7. Hard Prohibitions (PR Review Checklist)

- [ ] **No `Plan` / `Planner` concepts**: Do not re-introduce `Plan`, `PlanStatus`, plan-confirmation flows, or editable canvases.
- [ ] **No technical jargon in UI labels**: Use clean product naming (`运行窗口`, `产出文件`, `会话配置`, `新建会话`, `添加附件`). Never append `(PTY)`, `(TUI)`, `(DAG)`, or `(SSE)`.
- [ ] **No opaque shell overrides**: Keep `html`, `body`, `#root` transparent (`background: transparent`).
- [ ] **No missing `color-scheme`**: Every theme selector using `light-dark()` must explicitly declare `color-scheme`.
- [ ] **No plastic candy styling**: Avoid thick saturated button blurs, heavy drop shadows on static cards, or `transition: all`.
- [ ] **L-shaped shell discipline**: Preserve the continuous L-shaped `38px` top bar + `44px` left rail + italic `S` switcher wrapping the inset workspace card.
