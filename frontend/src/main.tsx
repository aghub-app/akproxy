if (import.meta.env.DEV) {
  import("react-grab");
}

import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { RouterProvider } from "react-router/dom";
import { router } from "@/app/router";
import { AppErrorBoundary } from "@/components/error-boundary";
import { currentLocale, translate } from "@/lib/i18n";
import { Providers } from "@/providers";
import "./index.css";

const root = document.getElementById("root");
if (!root) {
  throw new Error(translate("找不到根节点", currentLocale()));
}

createRoot(root).render(
  <StrictMode>
    <AppErrorBoundary>
      <Providers>
        <RouterProvider router={router} />
      </Providers>
    </AppErrorBoundary>
  </StrictMode>,
);
