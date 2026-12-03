# Suxuan 前端

React 19 / TypeScript / Vite。连接现有 Hub REST API 与 SSE，桌面目录选择和会话凭据使用 Electron preload 提供的桥接。

## 带假数据体验

在仓库根目录运行：

```sh
npm --prefix src/frontend run demo
```

首次使用需安装前端与桌面依赖：`npm --prefix src/frontend ci`、`npm --prefix desktop ci`。演示命令构建当前前端，打开独立的 Electron 窗口，无需启动 Go Hub。

内置 20 个任务、14 位团队成员、2 个智能体。覆盖待接受、待执行、执行中、完成、失败、拒绝、取消、发送中，以及输入传输中、结果文件缺失。可测试分页、搜索、排序、关系网、设置保存、头像上传和结果文件下载。

- **登录回归验证**：接受 → 选目录和 Agent → 执行；约 3 秒进入执行中，约 9 秒完成并产生可下载的模拟报告。
- **错误回退演练**：执行后进入模拟失败状态。
- **发布说明撰写**：发起人的任务，可请求取消并观察“取消中 → 已取消”。
- **搜索索引迁移**：输入仍在传输，执行按钮保持不可用。
- 系统顶部 **演示** 菜单：重置全部数据（macOS `⌘⇧R`）、模拟新任务（`⌘N`）、切换读取失败。普通刷新保留模拟状态，关闭演示后重新启动恢复初始数据。

模拟状态与头像仅保存在内存，不写真实数据库。目录选择使用原生对话框；模拟执行不会读取或修改该目录，也不会调用真实 Agent。点击下载会保存一份明确标识为演示结果的文件。

## 结构

- `src/app`：页面壳、设计变量、响应式布局和动效。
- `src/features`：任务、团队、智能体、设置、协作网络。
- `src/components`：可访问的按钮、头像、弹层和反馈组件。
- `src/api`：接口契约、查询缓存、分页合并和事件同步。
- `src/state`：导航、任务筛选和按任务保存的执行草稿；服务端数据统一由 React Query 管理。

任务在卡内展开。任务网络由卡内关系按钮打开，个人网络由头像菜单打开。Base UI 管理菜单和对话框的键盘操作与焦点，React Flow 渲染只读业务关系，Sonner 显示操作反馈。

## 开发与检查

在本目录运行：

```sh
npm ci
npm run dev
npm run build
npm test
npm run format:check
npm run test:ui
```

开发代理指向 `127.0.0.1:9090`。完整桌面启动方式见项目开发文档。

`test:ui` 需要先安装 `desktop` 的依赖。它会构建前端，用项目自己的 Electron 打开隐藏窗口，连接进程内的隔离测试 API，并检查鼠标、键盘、目录桥接、文件下载和页面状态。它不连接真实 Hub、不执行真实 Agent。自动检查使用 `scripts/fixtures.json`，交互演示使用 `scripts/demo-data.cjs`；二者复用 `scripts/fixture-server.cjs`，生产入口不导入这些模块。截图及结果写入 `docs/assets/steps/2026-11-15-ui-implementation/implementation/`。

## 当前业务边界

现有协议是一个发起人、一个执行人。关系网按真实任务与人物 ID 去重，用“发起／执行”连线表示交叉关系。多人分工、贡献汇总、发起人确认交付、失败任务新建 attempt、输入附件预览都需要后端能力；页面没有模拟这些操作。

本次实施说明见 `docs/steps/2026-11-15-ui-implementation/frontend-implementation.md`，视觉验证见 `docs/steps/2026-11-15-ui-implementation/design-qa.md`。
