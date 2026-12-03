import { useEffect, useRef, type KeyboardEvent } from "react";

const minimum = 24;
const maximum = 76;
const clamp = (value: number) =>
  Math.min(maximum, Math.max(minimum, Math.round(value)));

export function SplitDivider({
  orientation,
  value,
  onChange,
  label,
}: {
  orientation: "vertical" | "horizontal";
  value: number;
  onChange: (next: number) => void;
  label: string;
}) {
  const vertical = orientation === "vertical";
  const divider = useRef<HTMLDivElement>(null);
  const pointer = useRef<number | null>(null);
  useEffect(() => {
    const reset = () => {
      pointer.current = null;
    };
    const end = (event: PointerEvent) => {
      if (event.pointerId === pointer.current) reset();
    };
    const move = (event: PointerEvent) => {
      if (event.pointerId !== pointer.current) return;
      if (!(event.buttons & 1)) return reset();
      const bounds = divider.current?.parentElement?.getBoundingClientRect();
      if (!bounds) return;
      const offset = vertical
        ? event.clientX - bounds.left
        : event.clientY - bounds.top;
      const extent = vertical ? bounds.width : bounds.height;
      if (extent > 0) onChange(clamp((100 * offset) / extent));
    };
    const controller = new AbortController();
    const listeners = { capture: true, signal: controller.signal };
    window.addEventListener("pointermove", move, listeners);
    window.addEventListener("pointerup", end, listeners);
    window.addEventListener("pointercancel", end, listeners);
    window.addEventListener("blur", reset, listeners);
    return () => controller.abort();
  }, [onChange, vertical]);
  const keyboard = (event: KeyboardEvent<HTMLDivElement>) => {
    const increase = vertical ? "ArrowRight" : "ArrowDown";
    const decrease = vertical ? "ArrowLeft" : "ArrowUp";
    const next = {
      [increase]: value + 3,
      [decrease]: value - 3,
      Home: minimum,
      End: maximum,
    }[event.key];
    if (next === undefined) return;
    event.preventDefault();
    onChange(clamp(next));
  };
  return (
    <div
      ref={divider}
      role="separator"
      aria-label={label}
      aria-orientation={orientation}
      aria-valuemin={minimum}
      aria-valuemax={maximum}
      aria-valuenow={value}
      tabIndex={0}
      className={`v3-divider ${orientation}`}
      onKeyDown={keyboard}
      onPointerDown={(event) => {
        if (event.button !== 0 || pointer.current !== null) return;
        event.preventDefault();
        event.currentTarget.focus({ preventScroll: true });
        pointer.current = event.pointerId;
        event.currentTarget.setPointerCapture(event.pointerId);
      }}
    />
  );
}
