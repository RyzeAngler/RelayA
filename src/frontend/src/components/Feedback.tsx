import type { ReactNode } from "react";
import { CircleAlert, Inbox, LoaderCircle, RefreshCw } from "lucide-react";
import { formatErrorMessage } from "../api/queries";
import { Button } from "./Button";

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
  retry?: () => void;
}) {
  return (
    <div className="error-state" role="alert">
      <CircleAlert size={19} />
      <span>{formatErrorMessage(error)}</span>
      {retry && (
        <Button onClick={retry} variant="ghost">
          <RefreshCw size={15} />
          重试
        </Button>
      )}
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
