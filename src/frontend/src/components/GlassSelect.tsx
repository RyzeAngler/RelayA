import { Select } from "@base-ui/react/select";
import { Check, ChevronDown } from "lucide-react";
import { motion } from "motion/react";
import "./glass-select.css";

type Option<Value extends string> = { value: Value; label: string };

export function GlassSelect<Value extends string>({
  id,
  label,
  value,
  options,
  onChange,
  disabled,
}: {
  id?: string;
  label: string;
  value: Value | null;
  options: readonly Option<Value>[];
  onChange: (value: Value) => void;
  disabled?: boolean;
}) {
  return (
    <Select.Root<Value>
      items={options}
      value={value}
      disabled={disabled}
      onValueChange={(next) => {
        if (next !== null) onChange(next);
      }}
    >
      <Select.Trigger
        id={id}
        aria-label={label}
        className="glass-select-trigger"
        render={<motion.button type="button" whileTap={{ scale: 0.98 }} />}
      >
        <Select.Value className="glass-select-value" placeholder="暂无选项" />
        <Select.Icon className="glass-select-icon">
          <ChevronDown size={12} aria-hidden />
        </Select.Icon>
      </Select.Trigger>
      <Select.Portal>
        <Select.Positioner
          className="glass-select-positioner"
          alignItemWithTrigger={false}
          align="start"
          sideOffset={4}
        >
          <Select.Popup className="glass-select-popup">
            <Select.List>
              {options.map(({ value, label }) => (
                <Select.Item
                  key={value}
                  value={value}
                  data-value={value}
                  className="glass-select-option"
                >
                  <Select.ItemText>{label}</Select.ItemText>
                  <Select.ItemIndicator className="glass-select-check">
                    <Check size={13} aria-hidden />
                  </Select.ItemIndicator>
                </Select.Item>
              ))}
            </Select.List>
          </Select.Popup>
        </Select.Positioner>
      </Select.Portal>
    </Select.Root>
  );
}
