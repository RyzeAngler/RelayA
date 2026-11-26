import { toast } from "sonner";
import { formatErrorMessage } from "../api/queries";
import { copyText } from "../lib/format";
import { Button } from "./Button";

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
          .catch((error) => toast.error(formatErrorMessage(error)));
      }}
    >
      {label}
    </Button>
  );
}
