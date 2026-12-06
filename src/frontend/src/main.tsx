import { MotionConfig } from "motion/react";
import { shellSpring } from "./app/motion";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClientProvider } from "@tanstack/react-query";

import { App } from "./app/App";
import { queryClient } from "./api/queries";
import "./app/workspace.css";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <MotionConfig reducedMotion="user" transition={shellSpring}>
        <App />
      </MotionConfig>
    </QueryClientProvider>
  </StrictMode>,
);
