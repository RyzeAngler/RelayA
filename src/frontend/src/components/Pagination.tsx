import { ChevronLeft, ChevronRight } from "lucide-react";
import { IconButton } from "./Button";

export function Pagination({
  page,
  totalPages,
  onChange,
}: {
  page: number;
  totalPages: number;
  onChange: (page: number) => void;
}) {
  if (totalPages <= 1) return null;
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
        {page} / {totalPages}
      </span>
      <IconButton
        label="下一页"
        disabled={page >= totalPages}
        onClick={() => onChange(page + 1)}
      >
        <ChevronRight />
      </IconButton>
    </nav>
  );
}
