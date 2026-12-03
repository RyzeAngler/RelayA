import { memo } from "react";
import type { RoomMessage } from "../../../types/studio";
import { MessageContent } from "../MessageContent";

type Fields = Record<string, unknown>;
function fields(value: unknown): Fields {
  return typeof value === "object" && value !== null && !Array.isArray(value)
    ? (value as Fields)
    : {};
}

function printed(value: unknown): string {
  if (value == null) return "";
  return typeof value === "string" ? value : JSON.stringify(value, null, 2);
}

type Tool = {
  name: string;
  input: string;
  output: string;
  state: string;
};
type Entry = { text: string } | { tool: Tool };

function toolInput(name: string, parameters: unknown): string {
  if (typeof parameters === "string") {
    try {
      parameters = JSON.parse(parameters);
    } catch {
      return parameters as string;
    }
  }
  const args = fields(parameters);
  if (name === "run_command" && typeof args.CommandLine === "string")
    return args.CommandLine;
  return printed(parameters);
}

function transcript(message: RoomMessage): Entry[] {
  const parts: Entry[] = [];
  const tools = new Map<number, Tool>();
  let hasText = false;
  for (const step of message.trace_steps ?? []) {
    if (step.type === "text_delta" && step.text) {
      hasText = true;
      const last = parts.at(-1);
      if (last && "text" in last) last.text += step.text;
      else parts.push({ text: step.text });
    }
    if (step.type === "tool_step") {
      const update = fields(fields(step.raw_json).step_update);
      const info = fields(update.tool_info);
      const index = update.step_index;
      let tool = typeof index === "number" ? tools.get(index) : undefined;
      if (!tool) {
        tool = { name: "", input: "", output: "", state: "" };
        parts.push({ tool });
        if (typeof index === "number") tools.set(index, tool);
      }
      tool.name = step.name || printed(info.name) || tool.name || "工具调用";
      tool.input = toolInput(tool.name, info.parameters) || tool.input;
      tool.output =
        step.error || printed(info.output) || step.text || tool.output;
      tool.state = printed(update.state) || tool.state;
    }
    if (step.error && step.type !== "tool_step")
      parts.push({ text: step.error });
  }
  if (message.content_markdown && !hasText)
    parts.push({ text: message.content_markdown });
  return parts;
}

function ToolOutput({ tool, running }: { tool: Tool; running: boolean }) {
  const command = tool.name === "run_command" && !!tool.input;
  const caption = command ? "执行命令" : tool.name;
  const output = command
    ? tool.output.match(
        /^(?:Created At:[^\n]*\n)?(?:Completed At:[^\n]*\n)?Command exited with code (-?\d+)\.\r?\n\s*Command output:\r?\n([\s\S]*)$/,
      )
    : undefined;
  return (
    <div className="agy-tool">
      <div className="agy-tool-label">
        {caption}
        {running && tool.state === "ACTIVE" && " · 运行中"}
        {output && " · 退出码 " + output[1]}
      </div>
      {tool.input && <pre className="agy-tool-input">{tool.input}</pre>}
      {(output ? output[2] : tool.output) && (
        <pre className="agy-tool-output">
          {output ? output[2] : tool.output}
        </pre>
      )}
    </div>
  );
}

export const AntigravityTurn = memo(function AntigravityTurn({
  message,
}: {
  message: RoomMessage;
}) {
  return transcript(message).map((part, i) =>
    "text" in part ? (
      <MessageContent key={i} content={part.text} />
    ) : (
      <ToolOutput
        key={i}
        tool={part.tool}
        running={message.status === "streaming"}
      />
    ),
  );
});
