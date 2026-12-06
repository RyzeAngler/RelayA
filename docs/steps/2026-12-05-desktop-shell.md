---
doc_type: step
title: "L 型布局、原生桌面外壳与玻璃控件验收"
status: VERIFIED
design_ref: "../designs/2026-12-05-desktop-shell.md"
step_id: "step-01"
created_at: 2026-12-05
updated_at: 2026-12-05
---

# L 型布局与原生桌面外壳

桌面窗口、前端主题和工作区交互使用[根目录设计规范](../../DESIGN.md)。主进程管理窗口、托盘和后台服务。前端根据既有 Turn 事件计算 Run 的终态，主进程检查 IPC 来源、窗口焦点和通知内容。

Studio 与 Hub 恢复 `f6f33a4` 的 36px 顶栏、48px 图标栏、斜体 S 和原有项目会话列表。聊天、运行窗口、文件预览和会话配置保留原位置。交付方式、文件格式、终端成员和历史运行选择共用 Base UI 玻璃菜单。

## 验证

| 命令或场景 | 结果 |
| --- | --- |
| `make test-desktop && make test-frontend` | 桌面 41 项、前端 85 项均通过 |
| `npm --prefix src/frontend run test:ui` | 真实 Electron 窗口连接测试数据服务，33 项通过，渲染进程报错为 0 |
| macOS 原生壳与本机 Hub、Studio 进程 | 关窗后窗口隐藏，唤回时两个 PID 保持不变，退出应用后两个 PID 均已回收 |

Windows Mica 参数与通知交互通过桌面测试。Windows 原生材质和系统通知横幅仍需对应平台真机验证。
