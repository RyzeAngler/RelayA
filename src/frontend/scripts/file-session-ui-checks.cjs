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
  await clickLabel("交付方式");
  await click('[role="option"][data-value="files"]');
  await input('[aria-label="交付文件 1"]', "接口方案.md");
  await clickText("添加文件");
  await input('[aria-label="交付文件 2"]', "订单契约.json");
  await clickLabel("文件格式 2");
  await click('[role="option"][data-value="json"]');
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
  assert.deepEqual(submission.body.outputs, [
    { path: "接口方案.md", format: "stage-markdown" },
    { path: "订单契约.json", format: "json" },
  ]);
  assert.equal(submission.body.delivery_mode, "files");
  await until(
    "document.querySelector('.delivery-options [aria-label=交付方式]')?.textContent.includes('自动识别') && !document.querySelector('[aria-label=\"交付文件 1\"]')",
    "next turn starts with a clean delivery selection",
  );
  const run = api.studio.runs.find((p) => p.room_id === room.id);
  const turn = run.turns[0];
  const prefix =
    "docs/.suxuan/" + room.active_session_id + "/" + member.agent_type + "/";
  const files = submission.body.outputs.map((o) => prefix + o.path);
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
  await clickLabel("关闭");
  passed(
    "UUID session: specified Markdown and JSON, opened second attachment, wrote shared memory and answered native approval (Electron/fixture)",
  );
}
module.exports = { checkFileSession };
