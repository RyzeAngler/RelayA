import {
  useEffect,
  useState,
  type ComponentPropsWithRef,
  type ReactNode,
} from "react";
import { Dialog } from "@base-ui/react/dialog";
import { Tooltip } from "@base-ui/react/tooltip";
import { useQuery } from "@tanstack/react-query";
import {
  Check,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  Inbox,
  LoaderCircle,
  RefreshCw,
  X,
} from "lucide-react";
import { toast } from "sonner";
import { desktopApi } from "../api/desktopApi";
import { errorMessage } from "../api/queries";
import { copyText, taskLabels, taskTone, type Tone } from "../lib/format";
import type { TaskStatus } from "../types/api";

type ButtonProps = ComponentPropsWithRef<"button"> & {
  variant?: "primary" | "secondary" | "ghost" | "danger";
  busy?: boolean;
};
export function Button({
  variant = "secondary",
  busy,
  className = "",
  children,
  disabled,
  ...props
}: ButtonProps) {
  return (
    <button
      type="button"
      className={`button button-${variant} ${className}`}
      disabled={disabled || busy}
      aria-busy={busy || undefined}
      {...props}
    >
      {busy && <LoaderCircle size={17} className="spin" aria-hidden="true" />}
      {children}
    </button>
  );
}
export function IconButton({
  label,
  children,
  className = "",
  ...props
}: Omit<ComponentPropsWithRef<"button">, "aria-label"> & { label: string }) {
  return (
    <Tooltip.Root>
      <Tooltip.Trigger
        render={
          <button
            type="button"
            className={`icon-button ${className}`}
            aria-label={label}
            {...props}
          />
        }
      >
        {children}
      </Tooltip.Trigger>
      <Tooltip.Portal>
        <Tooltip.Positioner sideOffset={8}>
          <Tooltip.Popup className="tooltip">{label}</Tooltip.Popup>
        </Tooltip.Positioner>
      </Tooltip.Portal>
    </Tooltip.Root>
  );
}
export function Avatar({
  name,
  src,
  size = "medium",
}: {
  name: string;
  src?: string | null;
  size?: "small" | "medium" | "large";
}) {
  const [url, setUrl] = useState<string>();
  const avatar = useQuery({
    queryKey: ["avatar", src],
    queryFn: ({ signal }) => desktopApi.getAvatar(src!, signal),
    enabled: Boolean(src),
    staleTime: Infinity,
    retry: false,
  });
  useEffect(() => {
    if (!avatar.data) {
      setUrl(undefined);
      return;
    }
    const objectUrl = URL.createObjectURL(avatar.data);
    setUrl(objectUrl);
    return () => URL.revokeObjectURL(objectUrl);
  }, [avatar.data]);
  return (
    <span className={`avatar avatar-${size}`} aria-label={name || "本机身份"}>
      {url ? (
        <img src={url} alt="" onError={() => setUrl(undefined)} />
      ) : (
        [...(name.trim() || "R")][0]
      )}
    </span>
  );
}
export function Badge({
  tone = "neutral",
  children,
  pulse = false,
  icon,
}: {
  tone?: Tone;
  children: ReactNode;
  pulse?: boolean;
  icon?: ReactNode;
}) {
  return (
    <span className={`badge badge-${tone} ${pulse ? "is-live" : ""}`}>
      {icon ?? <span className="status-dot" aria-hidden="true" />}
      {children}
    </span>
  );
}
export function TaskBadge({
  status,
  cancelling,
}: {
  status: TaskStatus;
  cancelling?: boolean;
}) {
  return (
    <Badge
      tone={cancelling ? "amber" : taskTone(status)}
      pulse={status === "running" && !cancelling}
      icon={status === "completed" ? <Check size={13} /> : undefined}
    >
      {cancelling ? "取消中" : taskLabels[status]}
    </Badge>
  );
}
export function EmptyState({
  title,
  icon = <Inbox />,
  action,
}: {
  title: string;
  icon?: ReactNode;
  action?: ReactNode;
}) {
  return (
    <div className="empty-state">
      <span className="empty-icon">{icon}</span>
      <h2>{title}</h2>
      {action}
    </div>
  );
}
export function QueryError({
  error,
  retry,
}: {
  error: unknown;
  retry: () => void;
}) {
  return (
    <div className="error-state" role="alert">
      <CircleAlert size={19} />
      <span>{errorMessage(error)}</span>
      <Button onClick={retry} variant="ghost">
        <RefreshCw size={15} />
        重试
      </Button>
    </div>
  );
}
export function Loading({ label = "正在加载" }: { label?: string }) {
  return (
    <div className="loading-state" role="status">
      <LoaderCircle className="spin" size={22} />
      <span>{label}</span>
    </div>
  );
}
export function Pagination({
  page,
  pages,
  onChange,
}: {
  page: number;
  pages: number;
  onChange: (page: number) => void;
}) {
  if (pages <= 1) return null;
  return (
    <nav className="pagination" aria-label="分页">
      <IconButton
        label="上一页"
        disabled={page <= 1}
        onClick={() => onChange(page - 1)}
      >
        <ChevronLeft />
      </IconButton>
      <span aria-live="polite">
        {page} / {pages}
      </span>
      <IconButton
        label="下一页"
        disabled={page >= pages}
        onClick={() => onChange(page + 1)}
      >
        <ChevronRight />
      </IconButton>
    </nav>
  );
}
export function Modal({
  open,
  onClose,
  title,
  children,
  className = "",
  busy = false,
  description,
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  children: ReactNode;
  className?: string;
  busy?: boolean;
  description?: string;
}) {
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        if (!next && !busy) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Backdrop className="dialog-backdrop" />
        <Dialog.Viewport className="dialog-viewport">
          <Dialog.Popup className={`dialog ${className}`}>
            <header className="dialog-header">
              <Dialog.Title>{title}</Dialog.Title>
              <Dialog.Close
                className="icon-button"
                aria-label="关闭"
                disabled={busy}
              >
                <X size={18} />
              </Dialog.Close>
            </header>
            {description && (
              <Dialog.Description className="dialog-description">
                {description}
              </Dialog.Description>
            )}
            {children}
          </Dialog.Popup>
        </Dialog.Viewport>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
export function Confirm({
  open,
  title,
  description,
  confirmLabel,
  onConfirm,
  onClose,
  busy,
  danger = false,
}: {
  open: boolean;
  title: string;
  description: string;
  confirmLabel: string;
  onConfirm: () => void;
  onClose: () => void;
  busy?: boolean;
  danger?: boolean;
}) {
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={title}
      description={description}
      busy={busy}
      className="confirm-dialog"
    >
      <footer className="dialog-actions">
        <Button onClick={onClose} disabled={busy}>
          返回
        </Button>
        <Button
          variant={danger ? "danger" : "primary"}
          busy={busy}
          onClick={onConfirm}
        >
          {confirmLabel}
        </Button>
      </footer>
    </Modal>
  );
}
export function CopyButton({
  value,
  label = "复制",
}: {
  value: string;
  label?: string;
}) {
  return (
    <Button
      variant="ghost"
      className="compact"
      onClick={() => {
        void copyText(value)
          .then(() => toast.success("已复制"))
          .catch((error) => toast.error(errorMessage(error)));
      }}
    >
      {label}
    </Button>
  );
}
export function Section({
  title,
  icon,
  children,
  action,
  className = "",
}: {
  title: string;
  icon?: ReactNode;
  children: ReactNode;
  action?: ReactNode;
  className?: string;
}) {
  return (
    <section className={`surface section ${className}`}>
      <header className="section-header">
        <div className="section-heading">
          {icon && <span className="section-icon">{icon}</span>}
          <h2>{title}</h2>
        </div>
        {action}
      </header>
      {children}
    </section>
  );
}
