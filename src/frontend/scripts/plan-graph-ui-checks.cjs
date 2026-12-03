// An in-memory Studio room goes through the same REST and SSE routes as the desktop UI.
function seedReviewRoom(api) {
  const { studio } = api;
  const baseRoom = studio.rooms[0];
  const room = {
    ...baseRoom,
    id: "graph-room",
    active_session_id: "graph-session",
    title: "项目能力核验",
    host_agent_id: "graph-codex",
  };
  const members = ["codex", "antigravity"].map((type) => ({
    ...studio.agents.find((member) => member.agent_type === type),
    id: "graph-" + type,
    room_id: room.id,
  }));
  const [author, reviewer] = members;
  const outputPrefix = "docs/.suxuan/" + room.active_session_id + "/";
  function step(
    id,
    title,
    agent,
    role,
    task,
    dependencies,
    inputs,
    filename,
    round = 0,
  ) {
    return {
      id,
      title,
      task,
      agent_id: agent.id,
      role,
      mode: "read_only",
      depends_on: dependencies,
      input_files: inputs,
      output_file: outputPrefix + filename,
      round,
      status: "pending",
    };
  }
  const inventory = step(
    "inventory",
    "登记项目目录",
    author,
    "analyst",
    "列出已登记的目录。",
    [],
    [],
    "00-project.md",
  );
  const initial = step(
    "initial",
    "整理项目能力",
    author,
    "analyst",
    "按功能列出项目能力，并附上源码入口。",
    [],
    [inventory.output_file],
    "01-capabilities.md",
  );
  const review = step(
    "review",
    "逐项核验清单",
    reviewer,
    "verifier",
    "逐项对照源码，标注缺少入口的能力。",
    [initial.id],
    [initial.output_file],
    "02-review.md",
  );
  const revision = step(
    "revision",
    "补充调度入口",
    author,
    "analyst",
    "把调度器入口补充到原稿。",
    [review.id],
    [initial.output_file, review.output_file],
    "03-revision.md",
    1,
  );
  const verification = step(
    "verification",
    "复核修订稿",
    reviewer,
    "verifier",
    "逐项复核修订稿中的入口。",
    [revision.id],
    [initial.output_file, review.output_file, revision.output_file],
    "04-verification.md",
    1,
  );
  Object.assign(inventory, {
    status: "completed",
    message_id: "m-inventory",
    verdict: "done",
  });
  Object.assign(initial, {
    status: "completed",
    message_id: "m-initial",
    verdict: "done",
  });
  review.status = "running";
  review.on_needs_fix = { return_to_node_id: initial.id, max_rounds: 2 };

  function plan(id, seq, summary, nodes, status) {
    return {
      id,
      room_id: room.id,
      session_id: room.active_session_id,
      plan_seq: seq,
      source_msg_id: id + "-message",
      revision: 1,
      created_by_host: true,
      summary,
      status,
      nodes,
      updated_at: new Date().toISOString(),
    };
  }
  const priorPlan = plan(
    "inventory-plan",
    1,
    "登记项目目录",
    [inventory],
    "completed",
  );
  const currentPlan = plan(
    "review-plan",
    2,
    "项目能力清单核验",
    [initial, review],
    "running",
  );
  const message = (plan, body) => ({
    id: plan.source_msg_id,
    room_id: room.id,
    seq: plan.plan_seq,
    sender_kind: "user",
    status: "completed",
    content_markdown: body,
    created_at: new Date().toISOString(),
  });
  studio.rooms.push(room);
  studio.agents.push(...members);
  studio.messages.push(
    message(priorPlan, "登记本次核验的项目目录。"),
    message(
      currentPlan,
      `@{${author.id}:Codex} 整理项目能力清单，交给 @{${reviewer.id}:Antigravity} 逐项核验。`,
    ),
  );
  studio.plans.push(priorPlan, currentPlan);
  studio.planArtifacts.set(
    inventory.output_file,
    "# 本次核验范围\n项目目录是 src/backend 和 src/frontend。",
  );
  studio.planArtifacts.set(
    initial.output_file,
    "# 项目能力清单\n已归档工作会话、任务调度和产物读取三项能力。",
  );
  api.publishStudio("room.updated", {
    room_id: room.id,
    project_id: room.project_id,
  });
  return {
    room,
    initial,
    review,
    revision,
    verification,
    inventory,
    addRework() {
      Object.assign(review, {
        status: "completed",
        verdict: "needs_fix",
        message_id: "m-review",
      });
      revision.status = "running";
      currentPlan.nodes.push(revision, verification);
      currentPlan.revision++;
      api.publishStudio("plan.node.updated", {
        room_id: room.id,
        plan: currentPlan,
      });
    },
  };
}

async function checkPlanGraph({
  api,
  win,
  until,
  click,
  clickText,
  clickExpression,
  evaluate,
  passed,
  screenshot,
  assert,
  pause,
}) {
  const {
    room,
    initial,
    review,
    revision,
    verification,
    inventory,
    addRework,
  } = seedReviewRoom(api);
  win.setContentSize(1280, 1380);
  const select = (node) => `[data-plan-node="${node.id}"]`;
  const section = (node, port) => select(node) + ` [data-plan-port="${port}"]`;
  const file = (node, path) =>
    select(node) + ` button[data-artifact-path="${path}"]`;
  const find = (selector) =>
    "document.querySelector(" + JSON.stringify(selector) + ")";
  const expanded = (node, port) =>
    find(section(node, port)) + "?.getAttribute('aria-expanded') === 'true'";
  const current = ".plan-card:has(" + select(review) + ")";
  const allClosed = `[...${find(current)}.querySelectorAll('[data-plan-port]')].every(port => port.getAttribute('aria-expanded') === 'false')`;
  async function showDialog(node, path, expected) {
    await click(file(node, path));
    await until(
      "document.querySelector('.dialog')?.textContent.includes(" +
        JSON.stringify(expected) +
        ")",
      "Markdown file belongs to its producing node",
    );
    await click(".dialog [aria-label='关闭']");
  }
  await until(
    `[...document.querySelectorAll('button')].some(button => button.textContent.trim() === ${JSON.stringify(room.title)})`,
    "review room available",
  );
  await clickText(room.title);
  await until(
    `!!${find(select(review))} && !!${find(select(inventory))}`,
    "single-node and multi-node plans",
  );
  assert.equal(
    await evaluate(
      find(select(inventory)) + ".closest('.plan-graph') === null",
    ),
    true,
  );
  assert.ok(await evaluate(allClosed));
  assert.ok(
    await evaluate(
      `!!${find(current)}.querySelector('[aria-label="显示全图"]')`,
    ),
  );
  assert.ok(
    !api.requests.some(
      (request) =>
        request.route.includes("/rooms/graph-room/plans/") &&
        request.route.endsWith("/artifact"),
    ),
  );
  await click(section(initial, "input"));
  await showDialog(initial, inventory.output_file, "本次核验范围");
  assert.ok(
    api.requests.some((request) =>
      request.route.endsWith("/inventory-plan/nodes/inventory/artifact"),
    ),
  );
  await click(section(initial, "input"));
  await click(section(review, "input"));
  await showDialog(review, initial.output_file, "已归档工作会话");
  await click(section(review, "output"));
  assert.equal(
    await evaluate(`!!${find(file(review, review.output_file))}`),
    false,
  );
  passed(
    "collapsed plan cards load no artifacts; first input opens Markdown from its owning earlier plan, pending output has no link",
  );

  addRework();
  await until(
    `!!${find(select(verification))} && ${expanded(review, "input")} && ${expanded(review, "output")}`,
    "rework preserves both open sections",
  );
  await until(
    `${find(select(review))}.textContent.includes('未找到节点产物')`,
    "missing committed receipt shows error",
  );
  api.studio.planArtifacts.set(
    review.output_file,
    "# 核验意见\n任务调度缺少对应的源码入口，请补充调度器位置。",
  );
  await clickExpression(
    `[...${find(select(review))}.querySelectorAll('button')].find(button => button.textContent.includes('重试'))`,
  );
  await until(
    `${find(select(review))}.textContent.includes('调度器位置')`,
    "successful retry reads receipt excerpt",
  );
  await showDialog(review, review.output_file, "任务调度缺少");
  await click(section(review, "input"));
  await click(section(review, "output"));
  await until(allClosed, "all four nodes collapsed");
  await until(
    `${find(current)}.querySelectorAll('.react-flow__edge-path').length === 3 && ${find(current)}.textContent.includes('退回修订')`,
    "all three dependency edges include an explicit rework handoff",
  );
  async function captureGraph(name) {
    await evaluate(
      "document.querySelectorAll('.studio-message')[1].scrollIntoView({block:'start',behavior:'instant'})",
    );
    await pause(300);
    const bounds = await evaluate(`(() => {
      const message = document.querySelectorAll('.studio-message')[1].getBoundingClientRect();
      const card = ${find(current)}.getBoundingClientRect();
      const timeline = document.querySelector('.studio-timeline').getBoundingClientRect();
      if (message.top < timeline.top - 1 || card.bottom > timeline.bottom + 1) throw Error('Plan does not fit in screenshot');
      const x = Math.floor(Math.min(card.x,message.x)) - 12;
      const y = Math.max(Math.ceil(timeline.top),Math.floor(message.top) - 8);
      return {x,y,width:Math.ceil(Math.max(card.right,message.right)) - x + 12,height:Math.ceil(card.bottom) - y + 6};
    })()`);
    await screenshot(name, bounds);
  }
  await captureGraph("chat-agent-graph-folded");
  await click(section(review, "input"));
  await click(section(review, "output"));
  await captureGraph("chat-agent-graph-expanded");
  await click(section(verification, "input"));
  assert.ok(
    await evaluate(
      `!!${find(file(verification, initial.output_file))} && !!${find(file(verification, review.output_file))} && !${find(file(verification, revision.output_file))}`,
    ),
  );
  passed(
    "live rework retains open nodes, missing committed Markdown can be retried, pending upstream documents remain unclickable",
  );

  win.setContentSize(390, 844);
  await until(
    `window.innerWidth === 390 && !!${find(select(verification))}`,
    "390px chat graph",
  );
  const sidebarToggle = '[aria-label="切换侧边栏"]';
  const sidebarOpen =
    find(sidebarToggle) + ".getAttribute('aria-expanded') === 'true'";
  await until(
    "!(" + sidebarOpen + ")",
    "narrow chat starts with navigation collapsed",
  );
  await click(sidebarToggle);
  await until(sidebarOpen, "mobile sidebar opened over the conversation");
  await pause(350);
  const boxes = await evaluate(
    `[...${find(current)}.querySelectorAll('[data-plan-node]')].map(element => element.getBoundingClientRect().toJSON())`,
  );
  assert.equal(boxes.length, 4);
  for (let index = 0; index < boxes.length; index++) {
    const box = boxes[index];
    assert.ok(
      box.width > 180 && box.left >= -1 && box.right <= 391,
      `node ${index + 1} remains readable at 390px: x=${box.left}, width=${box.width}, right=${box.right}`,
    );
    if (index)
      assert.ok(
        box.top >= boxes[index - 1].bottom - 1,
        "expanded nodes do not overlap",
      );
  }
  assert.ok(
    await evaluate(
      `document.documentElement.scrollWidth <= window.innerWidth+1`,
    ),
  );
  await click(sidebarToggle);
  await until("!(" + sidebarOpen + ")", "dismiss mobile navigation");
  await evaluate(find(section(verification, "output")) + ".focus()");
  for (const type of ["keyDown", "keyUp"])
    win.webContents.sendInputEvent({ type, keyCode: "Space" });
  await until(
    expanded(verification, "output"),
    "Space opens the focused output",
  );
  passed(
    "390px flow stays vertically ordered and unclipped, keyboard opens the focused node output",
  );
  win.setContentSize(1440, 960);
}
module.exports = { checkPlanGraph };
