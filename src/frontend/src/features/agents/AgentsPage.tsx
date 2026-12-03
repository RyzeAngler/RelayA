import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { FolderOpen, RefreshCw } from "lucide-react";
import { toast } from "sonner";
import { studioApi } from "../../api/studioApi";
import { studioQueries } from "../../api/studioQueries";
import { Button, Loading, QueryError } from "../../components/ui";
import { getDesktopBridge } from "../../lib/desktopBridge";
import { AgentConfigGrid } from "./AgentConfigGrid";
import { BackgroundDaemonsPanel } from "./BackgroundDaemonsPanel";

export function AgentsPage() {
  const catalog = useQuery(studioQueries.catalog());
  const client = useQueryClient();
  const [openingDir, setOpeningDir] = useState(false);
  const canOpenAdapterDir = Boolean(getDesktopBridge()?.openAdapterDirectory);

  const scan = useMutation({
    mutationFn: studioApi.refreshCatalog,
    onSuccess: async (snapshot) => {
      await client.cancelQueries({
        queryKey: studioQueries.catalog().queryKey,
      });
      client.setQueryData(studioQueries.catalog().queryKey, snapshot);
      void client.invalidateQueries({ queryKey: ["studio", "models"] });
      void client.invalidateQueries({ queryKey: ["studio", "usage"] });
    },
  });

  async function openAdapterDirectory() {
    const open = getDesktopBridge()?.openAdapterDirectory;
    if (!open || openingDir) return;
    setOpeningDir(true);
    try {
      await open();
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : "无法打开外置插件目录",
      );
    } finally {
      setOpeningDir(false);
    }
  }

  const adapterDirs = catalog.data?.adapter_dirs?.filter(Boolean) ?? [];

  return (
    <div className="page studio-agents-page">
      <header className="page-heading">
        <div>
          <h1>本机智能体</h1>
          <p className="muted page-subtitle">
            只读发现本机 CLI 与外置适配器插件 · 复用原生登录，不托管账号或模型
          </p>
        </div>
        <div className="button-row">
          {canOpenAdapterDir && (
            <Button
              busy={openingDir}
              onClick={() => void openAdapterDirectory()}
            >
              {!openingDir && <FolderOpen size={15} />}
              打开插件目录
            </Button>
          )}
          <Button
            busy={scan.isPending || catalog.isPending}
            onClick={() => scan.mutate()}
          >
            {!(scan.isPending || catalog.isPending) && <RefreshCw size={15} />}
            重新扫描
          </Button>
        </div>
      </header>
      {scan.isPending && <p role="status">正在扫描本机适配器…</p>}
      {scan.isError && (
        <QueryError error={scan.error} retry={() => scan.mutate()} />
      )}
      {catalog.isError ? (
        <QueryError
          error={catalog.error}
          retry={() => void catalog.refetch()}
        />
      ) : catalog.isPending ? (
        <Loading />
      ) : (
        <AgentConfigGrid
          agents={catalog.data.agents}
          adapterDirs={adapterDirs}
          diagnostics={catalog.data.diagnostics ?? []}
        />
      )}
      <BackgroundDaemonsPanel />
    </div>
  );
}
