import "../hub.css";
import { useEffect, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Check, Search, SlidersHorizontal, X } from "lucide-react";
import { Menu } from "@base-ui/react/menu";
import { useShallow } from "zustand/react/shallow";
import { queries } from "../../api/queries";
import {
  EmptyState,
  IconButton,
  Loading,
  Pagination,
  QueryError,
} from "../../components/ui";
import {
  useWorkspace,
  type NetworkCenter,
  type Scope,
} from "../../state/workspace";
import { filters, matchesFilter, selectTasks } from "./model";
import { TaskCard } from "./TaskCard";
import { AgentIcon } from "../studio/AgentIcon";
import { formatRelativeTime, taskLabels } from "../../lib/format";

const PAGE_SIZE = 8;
export function TasksPage({
  onNetwork,
}: {
  onNetwork: (center: NetworkCenter) => void;
}) {
  const tasks = useQuery(queries.tasks());
  const agents = useQuery(queries.agents());
  const [toolsOpen, setToolsOpen] = useState(false);
  const node = useQuery(queries.node());
  const {
    scope,
    filter,
    sort,
    search,
    taskPage,
    expandedTask,
    revealTask,
    setTaskView,
  } = useWorkspace(
    useShallow((state) => ({
      scope: state.scope,
      filter: state.filter,
      sort: state.sort,
      search: state.search,
      taskPage: state.taskPage,
      expandedTask: state.expandedTask,
      revealTask: state.revealTask,
      setTaskView: state.setTaskView,
    })),
  );
  const scoped = useMemo(
    () =>
      selectTasks(
        tasks.data ?? [],
        node.data?.person.person_id ?? "",
        scope,
        search,
      ).sort(
        (a, b) =>
          (sort === "updated"
            ? b.updated_at.localeCompare(a.updated_at)
            : b.created_at.localeCompare(a.created_at)) ||
          a.task_id.localeCompare(b.task_id),
      ),
    [tasks.data, node.data, scope, search, sort],
  );
  const visible = scoped.filter((task) => matchesFilter(task, filter));
  const totalPages = Math.max(1, Math.ceil(visible.length / PAGE_SIZE));
  const page = Math.min(taskPage, totalPages);
  const pageTasks = visible.slice((page - 1) * PAGE_SIZE, page * PAGE_SIZE);
  const selectedTask =
    pageTasks.find((task) => task.task_id === expandedTask) ?? pageTasks[0];
  useEffect(() => {
    if (!revealTask || !tasks.data) return;
    const index = visible.findIndex((task) => task.task_id === revealTask);
    setTaskView({
      taskPage: index < 0 ? 1 : Math.floor(index / PAGE_SIZE) + 1,
      revealTask: null,
    });
  }, [revealTask, tasks.data, visible, setTaskView]);
  return (
    <section className="hub-tasks-wrap" aria-label="跨机任务">
      <header className="hub-toolbar">
        <div className="hub-filter-row">
          <select
            className="select"
            aria-label="任务范围"
            value={scope}
            onChange={(event) =>
              setTaskView({
                scope: event.target.value as Scope,
                taskPage: 1,
                expandedTask: null,
              })
            }
          >
            <option value="all">与我有关</option>
            <option value="inbox">我收到的</option>
            <option value="sent">我发出的</option>
          </select>
          {filters.map((item) => (
            <button
              key={item.id}
              type="button"
              className={`chip-btn ${filter === item.id ? "active" : ""}`}
              aria-pressed={filter === item.id}
              onClick={() =>
                setTaskView({
                  filter: item.id,
                  taskPage: 1,
                  expandedTask: null,
                })
              }
            >
              {item.label}
            </button>
          ))}
        </div>
        <button
          type="button"
          className="hub-task-count mono"
          aria-label="搜索和排序任务"
          aria-expanded={toolsOpen}
          onClick={() => setToolsOpen(!toolsOpen)}
        >
          共 {visible.length} 条任务
        </button>
      </header>
      {toolsOpen && (
        <div className="task-search-tools">
          <label className="search-field">
            <Search size={18} />
            <input
              aria-label="搜索任务"
              placeholder="搜索任务"
              value={search}
              onChange={(event) =>
                setTaskView({
                  search: event.target.value,
                  taskPage: 1,
                  expandedTask: null,
                })
              }
            />
            {search && (
              <IconButton
                label="清空搜索"
                className="flat"
                onClick={() => setTaskView({ search: "", taskPage: 1 })}
              >
                <X size={15} />
              </IconButton>
            )}
          </label>
          <Menu.Root>
            <Menu.Trigger className="icon-button" aria-label="任务排序">
              <SlidersHorizontal />
            </Menu.Trigger>
            <Menu.Portal>
              <Menu.Positioner sideOffset={10} align="end">
                <Menu.Popup className="menu">
                  {(
                    [
                      { id: "created", label: "创建时间" },
                      { id: "updated", label: "最近更新" },
                    ] as const
                  ).map((option) => (
                    <Menu.Item
                      key={option.id}
                      className="menu-item"
                      onClick={() =>
                        setTaskView({ sort: option.id, taskPage: 1 })
                      }
                    >
                      <Check
                        size={16}
                        style={{
                          visibility: sort === option.id ? "visible" : "hidden",
                        }}
                      />
                      {option.label}
                    </Menu.Item>
                  ))}
                </Menu.Popup>
              </Menu.Positioner>
            </Menu.Portal>
          </Menu.Root>
        </div>
      )}
      {tasks.isError && (
        <QueryError error={tasks.error} retry={() => void tasks.refetch()} />
      )}
      {tasks.isPending ? (
        <Loading label="正在读取任务" />
      ) : visible.length ? (
        <div className="hub-split">
          <div className="hub-list" aria-label="任务列表">
            {pageTasks.map((task) => {
              const agent = agents.data?.items.find(
                (item) =>
                  (item.current_task_id ?? item.current_task?.task_id) ===
                  task.task_id,
              );
              const active = task.task_id === selectedTask.task_id;
              const phase = matchesFilter(task, "pending")
                ? "pending"
                : matchesFilter(task, "active")
                  ? "running"
                  : task.status === "completed"
                    ? "done"
                    : "";
              const tone =
                phase === "pending"
                  ? "warn"
                  : phase === "running"
                    ? "info"
                    : phase === "done"
                      ? "ok"
                      : "";
              return (
                <button
                  type="button"
                  className={`hub-task-row st-${phase} ${active ? "active" : ""}`}
                  key={task.task_id}
                  aria-current={active}
                  onClick={() => setTaskView({ expandedTask: task.task_id })}
                >
                  <span className="hub-between">
                    <span className="hub-id mono">
                      {task.task_id}
                      {agent && <AgentIcon type={agent.agent_type} size={13} />}
                    </span>
                    <span className={`badge ${tone}`}>
                      {task.status === "pending_acceptance"
                        ? "待处理"
                        : taskLabels[task.status]}
                    </span>
                  </span>
                  <strong>{task.title}</strong>
                  <span className="hub-between hub-meta">
                    <span>
                      {task.sender.display_name} → {task.recipient.display_name}
                    </span>
                    <time dateTime={task.updated_at}>
                      {formatRelativeTime(task.updated_at)}
                    </time>
                  </span>
                </button>
              );
            })}
          </div>
          <TaskCard
            key={selectedTask.task_id}
            task={selectedTask}
            onNetwork={() =>
              onNetwork({ kind: "task", id: selectedTask.task_id })
            }
          />
        </div>
      ) : (
        !tasks.isError && (
          <EmptyState
            title={
              search
                ? "没有匹配的任务"
                : filter === "all"
                  ? "暂无任务"
                  : `暂无${filters.find((item) => item.id === filter)?.label}任务`
            }
          />
        )
      )}
      <Pagination
        page={page}
        totalPages={totalPages}
        onChange={(next) => {
          setTaskView({ taskPage: next, expandedTask: null });
          window.scrollTo({ top: 0 });
        }}
      />
    </section>
  );
}
