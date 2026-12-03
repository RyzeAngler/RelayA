import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { getDesktopBridge, type ServiceName } from "../lib/desktopBridge";
import { initialServicesState, subscribeServices } from "./serviceClients";

const hubQueryKeys = new Set([
  "node",
  "settings",
  "connection",
  "agents",
  "tasks",
  "task",
  "team",
  "member",
  "avatar",
]);

export function useDesktopServices() {
  const client = useQueryClient();
  const [state, setState] = useState(initialServicesState);
  useEffect(() => {
    let previous = "";
    let previousStudio = "";
    return subscribeServices((next) => {
      const hub = next.hub;
      const key = `${hub.status}:${hub.baseUrl}:${hub.apiToken}`;
      if (previous !== key) {
        previous = key;
        const filters = {
          predicate: (query: { queryKey: readonly unknown[] }) =>
            hubQueryKeys.has(String(query.queryKey[0])),
        };
        // Cancel before removing so an old port cannot repopulate the new cache.
        void client.cancelQueries(filters).catch((error: unknown) => {
          console.error("Suxuan query cancellation failed", error);
        });
        client.removeQueries(filters);
      }
      const studioKey = `${next.studio.status}:${next.studio.baseUrl}:${next.studio.apiToken}`;
      if (previousStudio !== studioKey) {
        previousStudio = studioKey;
        void client
          .cancelQueries({ queryKey: ["studio"] })
          .catch((error: unknown) =>
            console.error("Studio query cancellation failed", error),
          );
        client.removeQueries({ queryKey: ["studio"] });
      }
      setState(next);
    });
  }, [client]);
  const services = getDesktopBridge()?.services;
  const restart = (service: ServiceName) => {
    if (!services) return Promise.reject(new Error("请重新启动本机服务"));
    return services.restart(service);
  };
  return { state, restart, managed: Boolean(services) };
}

export type DesktopServices = ReturnType<typeof useDesktopServices>;
