import {PluginsPage} from "@/features/plugins/page";
import { isServer } from "@/lib/runtime";
import { createHashRouter, Navigate } from "react-router";
import { RouteErrorFallback } from "@/components/error-boundary";
import { APISourcesPanel } from "@/features/api-sources";
import { ServicePage } from "@/features/pages";
import { SubscriptionIndex } from "@/features/subscriptions";
import { TrayPopover } from "@/features/tray";
import { HomePage } from "@/features/home";
import { subscriptions } from "@/lib/providers";
import { AppLayout } from "@/app/shell";

export const router = createHashRouter([
  {
    path: "/tray",
    element: <TrayRoute />,
    errorElement: <RouteErrorFallback />,
  },
  {
    path: "/",
    element: <AppLayout />,
    errorElement: <RouteErrorFallback />,
    children: [
      { index: true, element: <HomePage /> },
      { path: "service", element: <Navigate to="/settings" replace /> },
      { path: "settings", element: <ServicePage /> },
      { path: "subscriptions", element: <SubscriptionIndex /> },
      { path: "subscriptions/add", element: <Navigate to="/subscriptions?add=1" replace /> },
      ...subscriptions.map(({ id }) => ({
        path: id,
        element: <Navigate to="/subscriptions" replace />,
      })),
      { path: "plugins", element: <PluginsRoute /> },
      { path: "custom", element: <APISourcesPanel /> },
      { path: "openai", element: <Navigate to="/custom" replace /> },
      { path: "yaml", element: <Navigate to="/settings" replace /> },
    ],
  },
]);

function TrayRoute() {
  return isServer ? <Navigate to="/" replace /> : <TrayPopover />;
}

function PluginsRoute(){return isServer ? <Navigate to="/" replace/> : <PluginsPage/>}
