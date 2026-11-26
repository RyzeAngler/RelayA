import path from "node:path";
import { fileURLToPath } from "node:url";
import { defineConfig } from "vitest/config";

const frontendRoot = fileURLToPath(new URL(".", import.meta.url));
const frontendResolverAnchor = path.join(frontendRoot, "package.json");

export default defineConfig({
  plugins: [
    {
      name: "resolve-frontend-deps-for-tests",
      resolveId(source, importer) {
        if (
          importer &&
          !source.startsWith(".") &&
          !source.startsWith("/") &&
          !source.startsWith("\0") &&
          !source.startsWith("node:") &&
          !importer.startsWith(frontendRoot)
        ) {
          return this.resolve(source, frontendResolverAnchor, {
            skipSelf: true,
          });
        }
        return null;
      },
    },
  ],
  server: {
    fs: {
      allow: ["../.."],
    },
  },
  test: {
    include: ["../../tests/frontend/**/*.test.ts"],
    environment: "jsdom",
    restoreMocks: true,
    unstubGlobals: true,
  },
});
