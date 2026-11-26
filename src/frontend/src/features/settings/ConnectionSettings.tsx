import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Copy, Eye, EyeOff, Monitor, Network, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { desktopApi } from "../../api/desktopApi";
import { queries } from "../../api/queries";
import {
  Avatar,
  Badge,
  Button,
  Confirm,
  IconButton,
  Loading,
  QueryError,
  Section,
} from "../../components/ui";
import type { ConnectionPeer } from "../../types/api";
import { copyText } from "../../lib/format";

const peerLabels: Record<ConnectionPeer["connection_state"], string> = {
  authenticated: "在线",
  connecting: "连接中",
  handshaking: "握手中",
  authentication_failed: "密钥不匹配",
  discovered: "已发现",
  disconnected: "已断开",
};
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
  const [isKeyVisible, setIsKeyVisible] = useState(false);
  const [isClearDialogOpen, setIsClearDialogOpen] = useState(false);
  const isKeyValid = /^[a-fA-F0-9]{64}$/.test(key.trim());
  useEffect(() => {
    onDirtyChange(Boolean(key));
  }, [key, onDirtyChange]);
  const save = useMutation({
    mutationFn: () => desktopApi.updateConnectionKey(key.trim()),
    onSuccess: (value) => {
      client.setQueryData(queries.connection().queryKey, value);
      setKey("");
      setIsKeyVisible(false);
      void client.invalidateQueries({ queryKey: ["node"] });
      toast.success("连接已保存");
    },
  });
  const clear = useMutation({
    mutationFn: desktopApi.clearConnectionKey,
    onSuccess: (value) => {
      client.setQueryData(queries.connection().queryKey, value);
      setKey("");
      setIsClearDialogOpen(false);
      void client.invalidateQueries({ queryKey: ["node"] });
      toast.success("网络密钥已清除");
    },
  });
  const copying = useMutation({
    mutationFn: () => copyText(key),
    onSuccess: () => toast.success("网络密钥已复制"),
  });
  const isConnected = connection.data?.peers.some(
    (peer) => peer.connection_state === "authenticated",
  );
  return (
    <Section
      title="局域网连接"
      icon={<Network />}
      className="connection-settings"
      action={
        connection.data && (
          <Badge tone={isConnected ? "green" : "neutral"}>
            {isConnected
              ? "已连接"
              : connection.data.enabled
                ? "发现中"
                : "未配置"}
          </Badge>
        )
      }
    >
      {connection.isError && (
        <QueryError
          error={connection.error}
          retry={() => void connection.refetch()}
        />
      )}
      {connection.isPending ? (
        <Loading />
      ) : (
        connection.data && (
          <>
            <div className="connection-key-row">
              <label htmlFor="network-key">网络密钥</label>
              <div className="secret-input inset">
                <input
                  id="network-key"
                  aria-invalid={Boolean(key) && !isKeyValid}
                  value={key}
                  type={isKeyVisible ? "text" : "password"}
                  autoComplete="off"
                  spellCheck={false}
                  placeholder={
                    connection.data.key_configured
                      ? "已配置 · 输入新密钥以替换"
                      : "输入 64 位十六进制密钥"
                  }
                  onChange={(event) => setKey(event.target.value)}
                  onKeyDown={(event) => {
                    if (event.key === "Enter") {
                      event.preventDefault();
                      if (isKeyValid && !save.isPending) save.mutate();
                    }
                  }}
                  disabled={save.isPending || clear.isPending}
                />
                <IconButton
                  label={isKeyVisible ? "隐藏网络密钥" : "显示网络密钥"}
                  className="flat"
                  onClick={() => setIsKeyVisible(!isKeyVisible)}
                >
                  {isKeyVisible ? <EyeOff /> : <Eye />}
                </IconButton>
                {key && (
                  <IconButton
                    label="复制网络密钥"
                    className="flat"
                    onClick={() => copying.mutate()}
                  >
                    <Copy size={16} />
                  </IconButton>
                )}
              </div>
              <div className="button-row">
                <Button
                  disabled={save.isPending || clear.isPending}
                  onClick={() => {
                    setKey(generateNetworkKey());
                    setIsKeyVisible(false);
                  }}
                >
                  生成
                </Button>
                <Button
                  variant="primary"
                  busy={save.isPending}
                  disabled={!isKeyValid || clear.isPending}
                  onClick={() => save.mutate()}
                >
                  保存连接
                </Button>
              </div>
            </div>
            {Boolean(key) && !isKeyValid && (
              <p className="field-error">密钥需要 64 位十六进制字符</p>
            )}
            <div className="peers-heading">
              <span>{connection.data.peers.length} 个节点</span>
              {connection.data.key_fingerprint && (
                <span>
                  密钥指纹 <code>{connection.data.key_fingerprint}</code>
                </span>
              )}
            </div>
            {connection.data.peers.length ? (
              <div className="peer-list">
                {connection.data.peers.map((peer) => (
                  <div className="peer-row" key={peer.hub_id}>
                    <Avatar name={peer.display_name} size="small" />
                    <strong>{peer.display_name || "未命名节点"}</strong>
                    <span className="peer-device">
                      <Monitor size={17} />
                      {peer.device_name || peer.address}
                    </span>
                    <Badge
                      tone={
                        peer.connection_state === "authenticated"
                          ? "green"
                          : peer.connection_state === "authentication_failed"
                            ? "red"
                            : "neutral"
                      }
                    >
                      {peerLabels[peer.connection_state]}
                    </Badge>
                    <span className="latency">
                      {peer.connection_state === "authenticated"
                        ? `${peer.latency_ms} ms`
                        : "—"}
                    </span>
                  </div>
                ))}
              </div>
            ) : (
              <p className="empty-inline">暂未发现其他节点</p>
            )}
            <div className="connection-bottom">
              <details className="technical-details">
                <summary>连接信息</summary>
                <dl className="metadata">
                  <div>
                    <dt>发现地址</dt>
                    <dd>{connection.data.discovery_address}</dd>
                  </div>
                  <div>
                    <dt>节点地址</dt>
                    <dd>{connection.data.peer_listen_address || "—"}</dd>
                  </div>
                </dl>
              </details>
              {connection.data.key_configured && (
                <Button
                  variant="ghost"
                  className="danger-text compact"
                  disabled={save.isPending || clear.isPending}
                  onClick={() => setIsClearDialogOpen(true)}
                >
                  <Trash2 size={15} />
                  清除密钥
                </Button>
              )}
            </div>
          </>
        )
      )}
      <Confirm
        open={isClearDialogOpen}
        title="清除网络密钥？"
        description="局域网连接和节点发现将停止。重新配置密钥后可以恢复连接。"
        confirmLabel="清除密钥"
        danger
        onClose={() => setIsClearDialogOpen(false)}
        busy={clear.isPending}
        onConfirm={() => clear.mutate()}
      />
    </Section>
  );
}
