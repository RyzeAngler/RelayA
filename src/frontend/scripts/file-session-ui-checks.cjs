async function checkFileSession(context, room, typeEditor, chatField) {
  const {
    api,
    click,
    clickLabel,
    clickText,
    input,
    evaluate,
    until,
    assert,
    passed,
    screenshot,
  } = context;
  const member = api.studio.agents.find((m) => m.room_id === room.id);
  await clickLabel("会话配置");
  await input(".shared-memory textarea", "订单字段保持兼容。");
  await click(".shared-memory button[type=submit]");
  await until(
    "document.querySelector('.shared-memory li')?.textContent.includes('订单字段保持兼容。')",
    "shared memory appears after explicit save",
  );
  const writes = api.requests.filter(
    (r) => r.method === "POST" && r.route.endsWith("/memory"),
  );
  assert.equal(writes.length, 1);
  assert.equal(writes[0].body.content, "订单字段保持兼容。");
  assert.ok(!("agent" in writes[0].body) && !("timestamp" in writes[0].body));
  await clickLabel("关闭");
  assert.equal(
    await evaluate(`document.querySelector('[aria-label="交付方式"]')`),
    null,
    "delivery mode selector is removed from the composer",
  );
  await clickLabel("添加附件");
  await until(
    `document.querySelector('.attach-chip-name')?.textContent === 'configured-codex'`,
    "attached file chip renders from native file picker",
  );
  await click(`[data-at="${member.id}"]`);
  await typeEditor(chatField, "生成订单文档和契约", false);
  await clickLabel("发送协作消息");
  await until(
    "!!document.querySelector('[aria-label=运行依赖]')",
    "file session dependency bar",
  );
  const submission = api.requests.findLast(
    (r) => r.method === "POST" && r.route.endsWith("/runs"),
  );
  assert.equal(submission.body.delivery_mode, "chat");
  assert.ok(
    submission.body.content_markdown.includes("/fixture/bin/configured-codex"),
    "attached file path is included in run submission",
  );
  await until(
    "!document.querySelector('.attach-chip')",
    "attachments clear after successful submission",
  );
  const run = api.studio.runs.find((p) => p.room_id === room.id);
  const turn = run.turns[0];
  const prefix =
    "docs/.suxuan/" + room.active_session_id + "/" + member.agent_type + "/";
  const files = [prefix + "接口方案.md", prefix + "订单契约.json"];
  api.studio.artifacts.set(
    files[0],
    "# 接口方案\n\n## 交付内容\n\n保留订单编号。\n\n## 依据与验证\n\n已核对客户端。\n",
  );
  const json = '{\n  "schema": "orders-v2"\n}\n';
  api.studio.artifacts.set(files[1], json);
  Object.assign(turn, {
    status: "completed",
    deliveries: files.map((path) => ({
      path,
      sha256: require("node:crypto")
        .createHash("sha256")
        .update(api.studio.artifacts.get(path))
        .digest("hex"),
      bytes: Buffer.byteLength(api.studio.artifacts.get(path)),
    })),
  });
  api.publishStudio("turn.updated", { room_id: room.id, turn });
  await until(
    "document.querySelectorAll('[data-artifact-path]').length===2",
    "both published files visible",
  );
  await click(`[data-artifact-path="${files[1]}"]`);
  await until(
    `document.querySelector('.studio-artifact-body pre code')?.textContent === ${JSON.stringify(json)} && document.querySelector('.studio-artifact-body')?.closest('[role=dialog]')?.querySelector('h2')?.textContent === '订单契约.json'`,
    "open the named second file and preserve original JSON whitespace",
  );
  await screenshot("run-second-attachment");
  await clickLabel("关闭");

  const historical = prefix + "历史项目概览.md";
  api.studio.artifacts.set(
    historical,
    "# 历史项目概览\n\n这个版本来自当前磁盘。\n",
  );
  Object.assign(turn, {
    deliveries: [],
    reported_files: [{ path: historical }],
  });
  api.publishStudio("turn.updated", { room_id: room.id, turn });
  await until(
    `document.querySelector('button[data-artifact-path="${historical}"]')?.textContent.includes('预览当前文件')`,
    "an already completed chat turn exposes the current file",
  );
  await click(`button[data-artifact-path="${historical}"]`);
  await until(
    `document.querySelector('.studio-artifact-body')?.textContent.includes('这个版本来自当前磁盘。') && document.querySelector('.artifact-source')?.textContent.includes('当前版本')`,
    "open the historical Markdown file with its current-version notice",
  );
  await clickLabel("关闭");

  api.studio.interactions = [
    {
      room_id: room.id,
      id: "fixture-permission",
      agent_id: member.id,
      kind: "approval",
      title: "需要授权读取订单样例",
    },
  ];
  api.publishStudio("stream.event", {
    room_id: room.id,
    stream_event: { type: "waiting_for_input", name: "interaction_requested" },
  });
  await until(
    "!!document.querySelector('[aria-label=成员等待你的操作]')",
    "pending native approval",
  );
  await clickText("仅允许这一次");
  await until(
    "!document.querySelector('[aria-label=成员等待你的操作]')",
    "native approval consumed",
  );
  assert.equal(
    api.requests.findLast((r) => r.route.endsWith("/answer")).body.outcome,
    "allowed-once",
  );
  await clickLabel("会话配置");
  await until(
    "document.querySelector('.shared-memory li')?.textContent.includes('订单字段保持兼容。')",
    "memory survives drawer reopening",
  );
  await screenshot("session-shared-memory");
  await clickText("编辑");
  await input(".shared-memory li textarea", "保留已有订单编号。");
  await clickText("保存");
  await until(
    "document.querySelector('.shared-memory li')?.textContent.includes('保留已有订单编号。')",
    "edit persisted and replaced the original entry",
  );
  const edit = api.requests.findLast(
    (r) => r.method === "PATCH" && r.route.includes("/memory/"),
  );
  assert.equal(edit.body.expected_version, 1);
  assert.equal(edit.body.content, "保留已有订单编号。");

  await clickText("删除");
  await clickText("取消");
  assert.ok(
    !api.requests.some(
      (r) => r.method === "DELETE" && r.route.includes("/memory/"),
    ),
    "cancel leaves the saved memory intact",
  );
  await clickText("删除");
  await clickText("确认删除");
  await until(
    "document.querySelector('.shared-memory')?.textContent.includes('此会话尚无共享记忆。')",
    "confirmed deletion removed the entry",
  );
  const removal = api.requests.findLast(
    (r) => r.method === "DELETE" && r.route.includes("/memory/"),
  );
  assert.equal(removal.route, edit.route);
  assert.equal(removal.body.expected_version, 2);
  await clickLabel("关闭");
  passed(
    "UUID session: open verified JSON and historical Markdown, add/edit/delete shared memory, and answer native approval (Electron/fixture)",
  );
}
module.exports = { checkFileSession };
