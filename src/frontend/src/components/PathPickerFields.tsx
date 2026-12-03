import { useId, useState } from "react";
import { File, FolderOpen, X } from "lucide-react";
import { getDesktopBridge } from "../lib/desktopBridge";

interface PickerProps {
  label: string;
  value: string;
  onChange: (path: string) => void;
  emptyLabel?: string;
  clearLabel?: string;
  disabled?: boolean;
}

type DirectoryProps = PickerProps & { allowCreate?: boolean };

export function DirectoryPickerField({
  allowCreate,
  ...props
}: DirectoryProps) {
  const bridge = getDesktopBridge();
  const select = bridge?.selectDirectory;
  return (
    <PathPickerField
      {...props}
      kind="directory"
      pick={
        select &&
        (() =>
          select({
            title: `选择${props.label}`,
            defaultPath: currentPath(props.value),
            allowCreate,
          }))
      }
    />
  );
}

export function FilePickerField(props: PickerProps) {
  const select = getDesktopBridge()?.selectFile;
  return (
    <PathPickerField
      {...props}
      kind="file"
      pick={
        select &&
        (() =>
          select({
            title: `选择${props.label}`,
            defaultPath: currentPath(props.value),
          }))
      }
    />
  );
}

function currentPath(value: string): string | undefined {
  return /^(?:\/|[A-Za-z]:[\\/]|\\\\)/.test(value) ? value : undefined;
}

function PathPickerField({
  label,
  value,
  onChange,
  emptyLabel,
  clearLabel,
  disabled,
  kind,
  pick,
}: PickerProps & {
  kind: "directory" | "file";
  pick?: () => Promise<string | null>;
}) {
  const labelID = useId();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const buttonText = kind === "directory" ? "选择目录" : "选择文件";
  const Icon = kind === "directory" ? FolderOpen : File;
  const choose = async () => {
    if (!pick || pending) return;
    setError("");
    setPending(true);
    try {
      const result = await pick();
      if (result !== null) onChange(result);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "无法打开系统选择器");
    } finally {
      setPending(false);
    }
  };
  return (
    <div className="path-picker-field" role="group" aria-labelledby={labelID}>
      <span id={labelID}>{label}</span>
      <div className="path-picker-row inset">
        <button
          type="button"
          className="path-picker-trigger"
          disabled={disabled || pending || !pick}
          onClick={() => void choose()}
          aria-label={`选择${label}`}
        >
          <Icon size={16} aria-hidden />
          <span className="path-picker-value" title={value}>
            {value || emptyLabel || `未${buttonText}`}
          </span>
          <span className="path-picker-action">
            {pending ? "正在选择…" : buttonText}
          </span>
        </button>
        {clearLabel && value && (
          <button
            type="button"
            className="path-picker-clear"
            aria-label={clearLabel}
            title={clearLabel}
            disabled={disabled || pending}
            onClick={() => {
              setError("");
              onChange("");
            }}
          >
            <X size={15} />
          </button>
        )}
      </div>
      {!pick && <small className="muted">请在桌面端{buttonText}。</small>}
      {error && <small role="alert">{error}</small>}
    </div>
  );
}
