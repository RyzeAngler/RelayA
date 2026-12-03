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
  const custom = Boolean(current && !model && catalog.custom_allowed);
  const efforts = model?.reasoning_efforts ?? catalog.reasoning_efforts ?? [];
  const supportsFast = model
    ? model.supports_fast_mode
    : catalog.supports_fast_mode;
  return (
    <fieldset
      className="v3-model-controls"
      disabled={disabled}
      aria-label="智能体模型设置"
    >
      {catalog.diagnostic && <p className="muted">{catalog.diagnostic}</p>}
      <label>
        模型
        <select
          value={custom ? "__custom__" : current}
          onChange={(event) => {
            const selected = event.target.value;
            change({
              model_name:
                selected === "__custom__"
                  ? catalog.default_model &&
                    !models.some((item) => item.id === catalog.default_model)
                    ? catalog.default_model
                    : " "
                  : selected,
              reasoning_effort: "",
              fast_mode: false,
            });
          }}
        >
          <option value="">
            {catalog.default_model
              ? `原生默认 · ${catalog.default_model}`
              : "由 CLI 决定"}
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
      </label>
      {custom && (
        <label>
          模型标识
          <input
            value={current === " " ? "" : current}
            onChange={(event) =>
              change({ ...value, model_name: event.target.value || " " })
            }
          />
        </label>
      )}
      <label>
        推理等级
        <select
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
      </label>
      <label className="v3-inline-field">
        <input
          type="checkbox"
          disabled={!supportsFast}
          checked={Boolean(value.fast_mode) && supportsFast}
          onChange={(event) =>
            change({ ...value, fast_mode: event.target.checked })
          }
        />
        极速模式
      </label>
    </fieldset>
  );
}
