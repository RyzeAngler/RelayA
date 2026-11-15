const path = require("node:path");
const os = require("node:os");
const base = require("./fixtures.json");

function createDemoData() {
  const fixture = structuredClone(base);
  const now = Date.now();
  const ago = (minutes) => new Date(now - minutes * 60_000).toISOString();
  const names = [
    "林远",
    "陈溪",
    "苏禾",
    "唐宁",
    "罗越",
    "许晴",
    "何川",
    "孟乔",
    "白露",
    "周然",
    "顾宁",
    "江岸",
    "余辰",
    "沈青",
  ];
  fixture.members = names.map((display_name, index) => {
    const member = structuredClone(base.members[index % 2]);
    const person_id = `demo-person-${index + 1}`;
    const device_id = `demo-device-${index + 1}`;
    const online = index < 11;
    const name = ["MacBook Pro", "Windows Workstation", "ThinkPad X1"][
      index % 3
    ];
    Object.assign(member, {
      person_id,
      display_name,
      presence_status: online ? "online" : "offline",
      current_device: online
        ? { device_id, name, relaya_version: "0.1.0" }
        : null,
      current_device_id: online ? device_id : null,
      can_receive_tasks: online,
      cannot_receive_reason: online ? null : "设备离线",
      latency_ms: online ? 8 + index * 3 : null,
      last_seen_at: ago(online ? 0 : index * 10),
    });
    member.devices = [
      {
        device_id,
        name,
        hostname: `demo-${index + 1}`,
        os: index % 3 === 0 ? "macOS" : "Windows",
        arch: index % 3 === 0 ? "arm64" : "x64",
        relaya: {
          status: member.presence_status,
          app_version: "0.1.0",
          protocol_version: "1",
          last_seen_at: member.last_seen_at,
        },
      },
    ];
    if (index === 0)
      member.devices.push({
        ...structuredClone(member.devices[0]),
        device_id: "demo-device-secondary",
        name: "Mac mini",
        relaya: { ...member.devices[0].relaya, status: "offline" },
      });
    return member;
  });
  fixture.connection.peers = fixture.members
    .slice(0, 4)
    .map((member, index) => ({
      ...structuredClone(base.connection.peers[0]),
      hub_id: `demo-hub-${index}`,
      person_id: member.person_id,
      device_id: member.current_device_id,
      display_name: member.display_name,
      device_name: member.current_device.name,
      address: `192.0.2.${index + 10}`,
      latency_ms: member.latency_ms,
      last_seen_at: ago(0),
    }));
  fixture.settings.storage = {
    data_directory: path.join(os.tmpdir(), "relaya-demo", "data"),
    file_directory: path.join(os.tmpdir(), "relaya-demo", "files"),
  };
  fixture.settings.last_saved_at = ago(5);
  fixture.agents.items.forEach((agent) => {
    agent.last_heartbeat_at = ago(0);
  });
  fixture.agents.checked_at = ago(0);
  const scenarios = [
    [
      "API 变更审查",
      "accepted",
      "inbox",
      "核对本轮接口变更，检查参数、错误响应和调用方影响。",
    ],
    [
      "登录回归验证",
      "pending_acceptance",
      "inbox",
      "覆盖登录、刷新会话、退出和过期令牌，整理回归结果。",
    ],
    [
      "发布说明撰写",
      "running",
      "sent",
      "根据本轮合并记录，整理功能变更与升级注意事项。",
    ],
    [
      "组件可访问性检查",
      "completed",
      "inbox",
      "检查按钮名称、键盘焦点、状态对比度与减少动态效果。",
    ],
    [
      "支付异常日志梳理",
      "failed",
      "sent",
      "按请求 ID 整理失败链路，定位重试与超时的触发条件。",
    ],
    [
      "周报汇总",
      "pending_acceptance",
      "inbox",
      "汇总本周交付项、进行中的工作和需要协调的问题。",
    ],
    [
      "缓存参数调整",
      "accepted",
      "inbox",
      "检查缓存失效策略，给出适合当前流量的参数建议。",
    ],
    [
      "国际化文案校对",
      "completed",
      "sent",
      "核对中英文提示语的一致性，检查长文本是否被截断。",
    ],
    [
      "搜索索引迁移",
      "accepted",
      "inbox",
      "核对索引字段、排序规则与迁移步骤；输入文件正在传输。",
    ],
    [
      "新版埋点方案",
      "pending_acceptance",
      "sent",
      "检查关键路径的事件命名、属性和触发时机。",
    ],
    [
      "错误回退演练",
      "accepted",
      "inbox",
      "执行一次受控失败，检查失败信息与已生成内容的保留情况。",
    ],
    [
      "依赖升级验证",
      "running",
      "sent",
      "检查构建依赖升级后的运行行为和锁文件变化。",
    ],
    [
      "文件同步核对",
      "completed",
      "inbox",
      "检查传输后的文件清单、体积与完整性。",
    ],
    [
      "文档目录整理",
      "rejected",
      "sent",
      "合并重复文档，整理面向使用者的入口。",
    ],
    [
      "临时压测",
      "cancelled",
      "sent",
      "记录并发请求下的耗时、错误率与资源占用。",
    ],
    ["离线节点配置", "queued", "sent", "同步开发节点配置，等待对方设备上线。"],
    [
      "构建脚本精简",
      "pending_acceptance",
      "inbox",
      "合并重复构建步骤，保留清晰的失败提示。",
    ],
    [
      "流式响应校验",
      "completed",
      "inbox",
      "检查事件顺序、重连恢复和分块字符边界。",
    ],
    [
      "移动端布局核查",
      "pending_acceptance",
      "inbox",
      "检查窄窗口下的任务卡、设置表单和弹层。",
    ],
    ["资源缓存排查", "failed", "inbox", "定位资源更新后仍展示旧内容的原因。"],
  ];
  const person = (member) => ({
    person_id: member.person_id,
    display_name: member.display_name,
    avatar_url: null,
  });
  fixture.tasks = scenarios.map(
    ([title, status, mailbox, description], index) => {
      const task = structuredClone(base.tasks[0]);
      const task_id = `DEMO-${String(index + 1).padStart(3, "0")}`;
      const other = person(
        fixture.members[index === 15 ? 13 : index % names.length],
      );
      Object.assign(task, {
        task_id,
        title,
        status,
        status_group: ["completed", "failed", "cancelled", "rejected"].includes(
          status,
        )
          ? status
          : status === "running"
            ? "running"
            : "pending",
        sender:
          mailbox === "inbox" ? other : structuredClone(fixture.node.person),
        recipient:
          mailbox === "inbox" ? structuredClone(fixture.node.person) : other,
        created_at: ago(10 + index * 17),
        received_at: status === "queued" ? null : ago(9 + index * 17),
        updated_at: ago(2 + index * 3),
        permissions: {
          can_accept: mailbox === "inbox" && status === "pending_acceptance",
          can_reject: mailbox === "inbox" && status === "pending_acceptance",
          can_execute: mailbox === "inbox" && status === "accepted",
        },
        payload: {
          title,
          description,
          expected_result: "提交检查结论、发现的问题和可复查的结果文件。",
          context_items: [
            {
              kind: "text",
              title: "验收范围",
              text: "覆盖主要路径与错误分支，保留可复现步骤。",
            },
          ],
          input_files: [
            {
              file_id: `${task_id}-input`,
              name: "requirements.md",
              mime_type: "text/markdown",
              size_bytes: 2600 + index * 135,
              availability: index === 8 ? "transferring" : "ready",
            },
          ],
        },
      });
      if (status === "completed")
        task.outcome = {
          status,
          summary: `${title}已完成。\n已核对主要路径并整理检查记录。`,
          items: [
            {
              id: `${task_id}-item`,
              kind: "text",
              title: "检查记录",
              content:
                "已核对任务要求\n已检查主要交互与边界状态\n结果文件已整理",
              ordinal: 1,
            },
          ],
          artifacts: [
            {
              artifact_id: `${task_id}-report`,
              name: "review-report.md",
              mime_type: "text/markdown",
              size_bytes: 180,
              availability: "ready",
            },
          ],
        };
      if (index === 12)
        task.outcome.artifacts.push({
          artifact_id: `${task_id}-missing`,
          name: "transfer-log.txt",
          mime_type: "text/plain",
          size_bytes: 3200,
          availability: "missing",
        });
      if (status === "failed")
        task.outcome = {
          status,
          failure: {
            code: "EXECUTION_TIMEOUT",
            message: "执行超时，未能完成全部检查。请查看任务输入与执行记录。",
          },
        };
      return task;
    },
  );
  return fixture;
}

module.exports = { createDemoData };
