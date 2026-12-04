import type { ReactNode } from "react";
import { Dialog } from "@base-ui/react/dialog";
import { X } from "lucide-react";
import { formatErrorMessage } from "../api/queries";
import { Button } from "./Button";

export function Modal({
  open,
  onClose,
  title,
  ariaLabel,
  children,
  className = "",
  busy = false,
  description,
}: {
  open: boolean;
  onClose: () => void;
  children: ReactNode;
  className?: string;
  busy?: boolean;
  description?: string;
} & (
  | { title: string; ariaLabel?: never }
  | { title?: never; ariaLabel: string }
)) {
  const closeButton = (
    <Dialog.Close className="icon-button" aria-label="关闭" disabled={busy}>
      <X size={18} />
    </Dialog.Close>
  );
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
          <Dialog.Popup
            className={`dialog ${className}`}
            aria-label={ariaLabel}
          >
            {title !== undefined ? (
              <header className="dialog-header">
                <Dialog.Title>{title}</Dialog.Title>
                {closeButton}
              </header>
            ) : (
              closeButton
            )}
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
  error,
}: {
  open: boolean;
  title: string;
  description?: string;
  confirmLabel: string;
  onConfirm: () => void;
  onClose: () => void;
  busy?: boolean;
  danger?: boolean;
  error?: unknown;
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
      {error !== undefined && error !== null && (
        <p className="error-message" role="alert">
          {formatErrorMessage(error)}
        </p>
      )}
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
