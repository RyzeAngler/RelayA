import { useId, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { studioQueries } from "../../api/studioQueries";
import { Loading, QueryError } from "../../components/ui";
import type { RoomAgentSettings, StudioAgentType } from "../../types/studio";

export function AgentModelControls({
  provider,
  value,
  change,
  disabled = false,
}: {
  provider: StudioAgentType;
  value: RoomAgentSettings;
  change: (settings: RoomAgentSettings) => void;
  disabled?: boolean;
}) {
  const modelId = useId();
  const effortId = useId();
  const [customDraft, setCustomDraft] = useState<string | null>(null);
  const query = useQuery(studioQueries.models(provider));
  if (query.isError)
    return (
      <QueryError error={query.error} retry={() => void query.refetch()} />
    );
  if (!query.data) return <Loading />;
  const catalog = query.data;
  const current = value.model_name;
  const models = catalog.models ?? [];
  const model = models.find(
    (option) => option.id === (current || catalog.default_model),
  );
  const custom =
    catalog.custom_allowed &&
    (customDraft !== null || Boolean(current && !model));
  const efforts = model?.reasoning_efforts ?? catalog.reasoning_efforts ?? [];
  const supportsFast = model
    ? model.supports_fast_mode
    : catalog.supports_fast_mode;
  return (
    <fieldset
      className="config-model-controls"
      disabled={disabled}
      aria-label="智能体模型设置"
    >
      {catalog.probe_failed && catalog.diagnostic && (
        <QueryError
          error={new Error(catalog.diagnostic)}
          retry={() => void query.refetch()}
        />
      )}
      <label htmlFor={modelId}>模型</label>
      <select
        id={modelId}
        className="select"
        value={custom ? "__custom__" : current}
        onChange={(event) => {
          const selected = event.target.value;
          if (selected === "__custom__") {
            setCustomDraft("");
            return;
          }
          setCustomDraft(null);
          change({
            model_name: selected,
            reasoning_effort: "",
            fast_mode: false,
          });
        }}
      >
        <option value="">
          {catalog.default_model ? `默认 · ${catalog.default_model}` : "默认"}
        </option>
        {!custom && current && !model && (
          <option value={current}>{current}</option>
        )}
        {models.map((option) => (
          <option key={option.id} value={option.id}>
            {option.display_name || option.id}
          </option>
        ))}
        {catalog.custom_allowed && (
          <option value="__custom__">自定义模型</option>
        )}
      </select>
      {custom && (
        <label>
          模型标识
          <input
            className="input"
            value={customDraft ?? current}
            onChange={(event) => setCustomDraft(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter") event.currentTarget.blur();
            }}
            onBlur={() => {
              const name = customDraft?.trim();
              if (name && name !== current)
                change({
                  model_name: name,
                  reasoning_effort: "",
                  fast_mode: false,
                });
              setCustomDraft(null);
            }}
          />
        </label>
      )}
      <div className="config-model-options">
        <div>
          <label htmlFor={effortId}>模型等级</label>
          <select
            id={effortId}
            className="select"
            disabled={!efforts.length}
            value={value.reasoning_effort ?? ""}
            onChange={(event) =>
              change({ ...value, reasoning_effort: event.target.value })
            }
          >
            <option value="">默认</option>
            {efforts.map((effort) => (
              <option key={effort} value={effort}>
                {effort}
              </option>
            ))}
          </select>
        </div>
        <label className="config-fast-toggle">
          <input
            type="checkbox"
            disabled={!supportsFast}
            checked={Boolean(value.fast_mode) && supportsFast}
            onChange={(event) =>
              change({ ...value, fast_mode: event.target.checked })
            }
          />
          极速开关
        </label>
      </div>
    </fieldset>
  );
}
