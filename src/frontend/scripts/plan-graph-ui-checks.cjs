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
    seq: plan.plan_seq + 1,
    sender_kind: "user",
    status: "completed",
    content_markdown: body,
    created_at: new Date().toISOString(),
  });
  studio.rooms.push(room);
  studio.agents.push(...members);
  // A real scrollable history makes a lost bottom anchor observable on opening.
  const history = {
    ...message(
      priorPlan,
      [
        "已按任务边界登记检查记录。",
        ...Array.from(
          { length: 54 },
          (_, index) =>
            `${index + 1}. 核对源码入口与执行记录（${String(index + 1).padStart(2, "0")}）`,
        ),
        "",
        "### 本次核验范围",
        "",
        "- 检查会话与消息是否能从本地存储恢复。",
        "- 核对执行计划中每个步骤依赖的输入文件。",
        "- 确认核验成员可以读取上一步交付的 Markdown。",
      ].join("\n"),
    ),
    id: "review-history",
    seq: 1,
    sender_kind: "agent",
    sender_agent_id: author.id,
  };
  studio.messages.push(
    history,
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
    appendReply(body) {
      const reply = {
        ...history,
        seq: studio.messages.at(-1).seq + 1,
        id: `graph-reply-${studio.messages.length}`,
        content_markdown: body,
      };
      studio.messages.push(reply);
      api.publishStudio("message.created", {
        room_id: room.id,
        message: reply,
      });
    },
    addDependency() {
      verification.depends_on = [initial.id, revision.id];
      currentPlan.revision++;
      api.publishStudio("plan.updated", {
        room_id: room.id,
        plan: currentPlan,
      });
    },
    startVerification() {
      revision.status = "completed";
      verification.status = "running";
      currentPlan.revision++;
      api.publishStudio("plan.node.updated", {
        room_id: room.id,
        plan: currentPlan,
      });
    },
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
    appendReply,
    addDependency,
    addRework,
    startVerification,
  } = seedReviewRoom(api);
  win.setContentSize(1440, 960);
  const select = (node) => `[data-plan-node="${node.id}"]`;
  const section = (node, port) => select(node) + ` [data-plan-port="${port}"]`;
  const file = (node, path) =>
    select(node) + ` button[data-artifact-path="${path}"]`;
  const find = (selector) =>
    "document.querySelector(" + JSON.stringify(selector) + ")";
  const expanded = (node, port) =>
    find(section(node, port)) + "?.getAttribute('aria-expanded') === 'true'";
  const current = ".plan-canvas-content:has(" + select(review) + ")";
  const allClosed = `[...${find(current)}.querySelectorAll('[data-plan-port]')].every(port => port.getAttribute('aria-expanded') === 'false')`;
  async function showDialog(node, path, expected) {
    await click(file(node, path));
    await until(
      "document.querySelector('.plan-artifact-preview')?.textContent.includes(" +
        JSON.stringify(expected) +
        ")",
      "Markdown file belongs to its producing node",
    );
    await click(".plan-artifact-preview [aria-label='关闭']");
  }
  await until(
    `[...document.querySelectorAll('button')].some(button => button.textContent.trim() === ${JSON.stringify(room.title)})`,
    "review room available",
  );
  await clickText(room.title);
  await until(
    "document.querySelector('.dag-dock select')?.options.length === 2",
    "both room plans listed",
  );
  const toggle = "[data-open-dag]";
  const chatEditor = '.composer-box [contenteditable="true"]';
  const latestVisible = `(() => {
    const timeline = document.querySelector('.timeline');
    const message = timeline.lastElementChild;
    const viewport = timeline.getBoundingClientRect();
    const latest = message.getBoundingClientRect();
    return latest.top >= viewport.top - 1 && latest.bottom <= viewport.bottom + 1
      && message.contains(document.elementFromPoint(latest.left + latest.width / 2, latest.bottom - 2));
  })()`;
  async function assertInlineLayout() {
    await until(
      `(() => {
      const chat = document.querySelector('.chat-col');
      const panel = chat.querySelector('.plan-canvas-panel');
      if (!panel || panel.closest('[role="dialog"]') || document.querySelector('.backdrop.open')) return false;
      if (chat.querySelectorAll('.timeline').length !== 1) return false;
      const canvas = panel.getBoundingClientRect();
      const column = chat.getBoundingClientRect();
      const bar = chat.querySelector('.dag-bar').getBoundingClientRect();
      const timeline = chat.querySelector('.timeline').getBoundingClientRect();
      const editor = chat.querySelector('.composer-box').getBoundingClientRect();
      return Math.abs(canvas.height - column.height / 2) <= 1
        && Math.abs(canvas.left - column.left) <= 1 && Math.abs(canvas.right - column.right) <= 1
        && canvas.top >= bar.bottom - 1 && canvas.bottom <= timeline.top + 1
        && timeline.height > 0 && timeline.bottom <= editor.top + 1 && editor.bottom <= column.bottom + 1;
    })()`,
      "in-flow canvas occupies exactly half the chat column and leaves an unobstructed timeline and composer",
    );
    assert.ok(
      await evaluate(
        "document.querySelector('[data-open-dag]').getAttribute('aria-expanded')==='true'",
      ),
    );
    try {
      await until(
        latestVisible,
        "last message visible in the reduced timeline",
      );
    } catch (error) {
      const geometry = await evaluate(`(() => {
        const timeline = document.querySelector('.timeline');
        const message = timeline.lastElementChild;
        const latest = message.getBoundingClientRect();
        const hit = document.elementFromPoint(latest.left + latest.width / 2, latest.bottom - 2);
        return {
          scrollTop: timeline.scrollTop,
          scrollHeight: timeline.scrollHeight,
          clientHeight: timeline.clientHeight,
          viewport: timeline.getBoundingClientRect().toJSON(),
          latest: latest.toJSON(),
          hit: hit?.className,
          backdropOpen: !!document.querySelector('.backdrop.open'),
        };
      })()`);
      throw new Error(error.message + " " + JSON.stringify(geometry), {
        cause: error,
      });
    }
  }
  async function assertGraphCentered(viewSelector, nodeSelector, count) {
    const measure = `(() => {
      const view = document.querySelector(${JSON.stringify(viewSelector)});
      if (!view) return null;
      const cards = [...view.querySelectorAll(${JSON.stringify(nodeSelector)})].map(card => card.getBoundingClientRect());
      if (cards.length !== ${count} || cards.some(card => !card.width || !card.height)) return null;
      const viewport = view.getBoundingClientRect();
      const left = Math.min(...cards.map(card => card.left));
      const top = Math.min(...cards.map(card => card.top));
      const right = Math.max(...cards.map(card => card.right));
      const bottom = Math.max(...cards.map(card => card.bottom));
      return {
        dx: (left + right - view.clientWidth) / 2 - viewport.left - view.clientLeft,
        dy: (top + bottom - view.clientHeight) / 2 - viewport.top - view.clientTop,
        scrollLeft: view.scrollLeft,
        scrollTop: view.scrollTop,
      };
    })()`;
    try {
      await until(
        `(() => { const bounds = ${measure}; return bounds && Math.abs(bounds.dx) <= 3 && Math.abs(bounds.dy) <= 3; })()`,
        "all plan nodes are centered horizontally and vertically on opening",
      );
    } catch (error) {
      throw new Error(
        error.message + " " + JSON.stringify(await evaluate(measure)),
        { cause: error },
      );
    }
  }
  const collapsed = `document.querySelector('[data-open-dag]').getAttribute('aria-expanded')==='false' && !document.querySelector('.plan-canvas-panel:not([hidden])')`;
  await until(collapsed, "canvas starts collapsed");
  await until(latestVisible, "chat follows its latest message before opening");
  await screenshot("plan-dock");
  const initialHeight = await evaluate(
    "document.querySelector('.timeline').clientHeight",
  );
  await click(toggle);
  await until(`!!${find(select(review))}`, "current multi-node plan opens");
  await assertInlineLayout();
  await assertGraphCentered(".dag-canvas", "[data-plan-node]", 2);
  await click(chatEditor);
  await win.webContents.insertText("继续核验");
  await until(
    `document.activeElement.matches('${chatEditor}') && document.activeElement.textContent.includes('继续核验')`,
    "editor remains writable with canvas open",
  );
  appendReply("已确认会话可以恢复，接下来核对任务调度和产物读取。");
  await until(
    `document.querySelector('.timeline').lastElementChild.textContent.includes('已确认会话可以恢复')`,
    "new reply received with canvas open",
  );
  await until(latestVisible, "new reply remains visible with canvas open");
  await screenshot("chat-inline-canvas");
  await click(toggle);
  await until(collapsed, "toggle collapses inline canvas");
  await until(
    `document.querySelector('.timeline').clientHeight === ${initialHeight}`,
    "closing the canvas restores timeline space",
  );
  await until(latestVisible, "latest reply remains visible after collapse");
  await evaluate(
    "document.querySelector('.timeline').scrollTo({top:0,behavior:'instant'})",
  );
  await until(
    "document.querySelector('.timeline').scrollTop === 0 && document.querySelector('.timeline').scrollHeight > document.querySelector('.timeline').clientHeight + 100",
    "scrolled back to earlier messages",
  );
  await click(toggle);
  appendReply("已完成第二项核验。");
  await until(
    `document.querySelector('.timeline').lastElementChild.textContent.includes('已完成第二项核验。')`,
    "new reply received while reading older messages",
  );
  assert.equal(
    await evaluate("document.querySelector('.timeline').scrollTop"),
    0,
  );
  await evaluate(
    "document.querySelector('.timeline').scrollTo({top:document.querySelector('.timeline').scrollHeight,behavior:'instant'})",
  );
  await until(latestVisible, "return to latest reply");
  passed(
    "inline half-height canvas preserves latest replies, draft input, and reading position",
  );
  assert.ok(await evaluate(allClosed));
  assert.ok(
    await evaluate(
      `${find(current)}.querySelectorAll('.dag-node').length === 2`,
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
    `${find(current)}.querySelectorAll('.dag-connector').length === 3 && ${find(select(revision))}.dataset.status === 'running'`,
    "all three dependency edges and the active revision render",
  );
  await screenshot("chat-agent-graph-folded");
  await click(section(review, "input"));
  await click(section(review, "output"));
  await screenshot("chat-agent-graph-expanded");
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
  await pause(350);
  await click(toggle);
  await until(
    collapsed,
    "close before opening a long chain on a narrow screen",
  );
  await click(toggle);
  await assertInlineLayout();
  await assertGraphCentered(".dag-canvas", "[data-plan-node]", 4);
  await screenshot("chat-inline-canvas-narrow");
  const boxes = await evaluate(
    `[...${find(current)}.querySelectorAll('[data-plan-node]')].map(element => element.getBoundingClientRect().toJSON())`,
  );
  assert.equal(boxes.length, 4);
  for (const [index, box] of boxes.entries()) {
    assert.equal(box.width, 274);
    if (index)
      assert.ok(
        box.left >= boxes[index - 1].right,
        "horizontal canvas keeps cards separated",
      );
  }
  assert.ok(
    await evaluate(
      "document.querySelector('.dag-canvas').scrollWidth>document.querySelector('.dag-canvas').clientWidth",
    ),
  );
  assert.ok(
    await evaluate(
      `document.documentElement.scrollWidth <= window.innerWidth+1`,
    ),
  );
  const cardVisible = (node) => `(() => {
    const canvas = document.querySelector('.dag-canvas').getBoundingClientRect();
    const card = ${find(select(node))}.getBoundingClientRect();
    return card.left >= canvas.left - 1 && card.right <= canvas.right + 1;
  })()`;
  await evaluate(find(section(initial, "output")) + ".focus()");
  await until(cardVisible(initial), "the leftmost card can be reached");
  appendReply("已经查看首个步骤的交付。");
  await until(
    "document.querySelector('.timeline').lastElementChild.textContent.includes('已经查看首个步骤的交付')",
    "new reply reaches the chat",
  );
  assert.ok(
    await evaluate(cardVisible(initial)),
    "a live update preserves horizontal browsing",
  );
  await evaluate(find(section(verification, "output")) + ".focus()");
  await until(cardVisible(verification), "the rightmost card can be reached");
  for (const type of ["keyDown", "keyUp"])
    win.webContents.sendInputEvent({ type, keyCode: "Space" });
  await until(
    expanded(verification, "output"),
    "Space opens the focused output",
  );
  passed(
    "390px chain opens centered, both ends are reachable and keyboard opens the focused node output",
  );
  await click(toggle);
  await until(collapsed, "close before opening a branched graph");
  addDependency();
  await click(toggle);
  await until(
    `document.querySelectorAll('.plan-canvas-panel .react-flow__node-task').length === 4`,
    "non-linear plan uses the interactive graph",
  );
  await assertInlineLayout();
  await assertGraphCentered(".plan-graph", ".react-flow__node", 4);
  await screenshot("chat-branched-canvas-centered");
  const transform =
    "document.querySelector('.plan-graph .react-flow__viewport').style.transform";
  const initialTransform = await evaluate(transform);
  await click('.plan-graph button[aria-label="放大"]');
  await until(
    transform + "!==" + JSON.stringify(initialTransform),
    "manual zoom takes effect",
  );
  const manualTransform = await evaluate(transform);
  startVerification();
  await until(
    find(select(verification)) + ".dataset.status === 'running'",
    "the next node starts",
  );
  assert.equal(
    await evaluate(transform),
    manualTransform,
    "node updates preserve manual zoom",
  );
  await click('.plan-canvas-panel button[aria-label="显示全图"]');
  await until(
    `(() => {
    const bounds = document.querySelector('.plan-canvas-panel').getBoundingClientRect();
    return [...document.querySelectorAll('.plan-canvas-panel .react-flow__node')].every(card=>{
      const rect = card.getBoundingClientRect();
      return rect.width > 0 && rect.height > 0 && rect.left >= bounds.left - 1 && rect.right <= bounds.right + 1
        && rect.top >= bounds.top - 1 && rect.bottom <= bounds.bottom + 1;
    });
  })()`,
    "branched plan fits inside the inline panel",
  );
  passed(
    "branched graph opens centered, preserves manual zoom across live node updates and fits on demand",
  );
  await click(toggle);
  await until(collapsed, "canvas collapsed into plan bar");
  await evaluate(
    `(() => {const field=document.querySelector('.dag-dock select');field.value='inventory-plan';field.dispatchEvent(new Event('change',{bubbles:true}));})()`,
  );
  await click(toggle);
  await until(
    `!!${find(select(inventory))} && !${find(select(review))}`,
    "single-node history remains available",
  );
  await assertGraphCentered(".dag-canvas", "[data-plan-node]", 1);
  await click(toggle);
  await until(collapsed, "canvas collapsed into plan bar");
  win.setContentSize(1440, 960);
}
module.exports = { checkPlanGraph };
