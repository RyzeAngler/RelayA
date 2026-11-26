import { useEffect, useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { Check, ChevronDown, Search, SlidersHorizontal, X } from "lucide-react";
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

const PAGE_SIZE = 8;
export function TasksPage({
  onNetwork,
}: {
  onNetwork: (center: NetworkCenter) => void;
}) {
  const tasks = useQuery(queries.tasks());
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
  useEffect(() => {
    if (!revealTask || !tasks.data) return;
    const index = visible.findIndex((task) => task.task_id === revealTask);
    setTaskView({
      taskPage: index < 0 ? 1 : Math.floor(index / PAGE_SIZE) + 1,
      revealTask: null,
    });
  }, [revealTask, tasks.data, visible, setTaskView]);
  return (
    <div className="page tasks-page">
      <header className="page-heading">
        <div className="heading-group">
          <h1>我的任务</h1>
          <div className="select-shell scope-select">
            <select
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
            <ChevronDown size={15} />
          </div>
        </div>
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
      </header>
      <div className="task-filters" aria-label="任务状态">
        {filters.map((item) => (
          <button
            key={item.id}
            type="button"
            className={`filter-button ${filter === item.id ? "selected" : ""}`}
            aria-pressed={filter === item.id}
            onClick={() =>
              setTaskView({ filter: item.id, taskPage: 1, expandedTask: null })
            }
          >
            {item.label}
            {item.id !== "all" && (
              <span>
                {scoped.filter((task) => matchesFilter(task, item.id)).length}
              </span>
            )}
          </button>
        ))}
      </div>
      {tasks.isError && (
        <QueryError error={tasks.error} retry={() => void tasks.refetch()} />
      )}
      {tasks.isPending ? (
        <Loading label="正在读取任务" />
      ) : visible.length ? (
        <div className="task-cards">
          {visible
            .slice((page - 1) * PAGE_SIZE, page * PAGE_SIZE)
            .map((task, index) => (
              <TaskCard
                key={task.task_id}
                task={task}
                index={index}
                expanded={expandedTask === task.task_id}
                onToggle={() =>
                  setTaskView({
                    expandedTask:
                      expandedTask === task.task_id ? null : task.task_id,
                  })
                }
                onNetwork={() => onNetwork({ kind: "task", id: task.task_id })}
              />
            ))}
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
    </div>
  );
}
