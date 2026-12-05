import { motion } from "motion/react";
import { Dialog } from "@base-ui/react/dialog";
import type { ReactNode } from "react";

export function WorkspaceDialog({
  title,
  onClose,
  drawer = false,
  className = "",
  children,
}: {
  title: string;
  onClose: () => void;
  drawer?: boolean;
  className?: string;
  children: ReactNode;
}) {
  return (
    <Dialog.Root
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Viewport className={`backdrop open${drawer ? " drawer" : ""}`}>
          <Dialog.Popup
            render={
              drawer ? (
                <motion.div
                  initial={{ x: 8, opacity: 0 }}
                  animate={{ x: 0, opacity: 1 }}
                  exit={{ x: 8, opacity: 0 }}
                />
              ) : undefined
            }
            className={`${drawer ? "drawer-box" : "modal-box"} ${className}`}
          >
            <div className="modal-head">
              <Dialog.Title style={{ font: "inherit" }}>{title}</Dialog.Title>
              <Dialog.Close className="chip-btn" aria-label="关闭">
                关闭
              </Dialog.Close>
            </div>
            {children}
          </Dialog.Popup>
        </Dialog.Viewport>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
