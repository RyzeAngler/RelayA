import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { desktopApi } from "../../api/desktopApi";
import { queries } from "../../api/queries";
import { Loading, QueryError } from "../../components/ui";

export function generateNetworkKey() {
  return Array.from(crypto.getRandomValues(new Uint8Array(32)), (byte) =>
    byte.toString(16).padStart(2, "0"),
  ).join("");
}
export function ConnectionSettings({
  onDirtyChange,
}: {
  onDirtyChange: (dirty: boolean) => void;
}) {
  const connection = useQuery(queries.connection());
  const client = useQueryClient();
  const [key, setKey] = useState("");
  const valid = /^[a-fA-F0-9]{64}$/.test(key.trim());
  useEffect(() => {
    onDirtyChange(Boolean(key));
    return () => onDirtyChange(false);
  }, [key, onDirtyChange]);
  const save = useMutation({
    mutationFn: () => desktopApi.updateConnectionKey(key.trim()),
    onSuccess: (value) => {
      client.setQueryData(queries.connection().queryKey, value);
      setKey("");
      void client.invalidateQueries({ queryKey: ["node"] });
      toast.success("密钥已保存");
    },
  });
  if (connection.isPending) return <Loading />;
  if (connection.isError)
    return (
      <QueryError
        error={connection.error}
        retry={() => void connection.refetch()}
      />
    );
  return (
    <form
      className="surface-card"
      onSubmit={(e) => {
        e.preventDefault();
        if (valid && !save.isPending) save.mutate();
      }}
    >
      <div className="pair-key-row">
        <input
          className="input mono"
          id="setPairKey"
          type="text"
          aria-label="配对密钥"
          aria-invalid={Boolean(key) && !valid}
          autoComplete="off"
          spellCheck={false}
          placeholder={connection.data.key_configured ? "••••••••" : undefined}
          value={key}
          disabled={save.isPending}
          onChange={(e) => setKey(e.target.value)}
        />
        <button
          type="button"
          className="btn-secondary"
          disabled={save.isPending}
          onClick={() => setKey(generateNetworkKey())}
        >
          重新生成
        </button>
        <button
          type="submit"
          className="btn-primary"
          disabled={!valid || save.isPending}
        >
          保存密钥
        </button>
      </div>
      {key && !valid && (
        <span role="alert" className="error-message">
          密钥需要 64 位十六进制字符
        </span>
      )}
      {save.isError && <QueryError error={save.error} />}
    </form>
  );
}
