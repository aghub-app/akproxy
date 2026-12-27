import { createHashRouter, Navigate } from "react-router";
import { APISourcesPanel } from "@/features/api-sources";
import { AccountsPanel } from "@/features/accounts";
import { ServicePage } from "@/features/pages";
import { SubscriptionIndex } from "@/features/subscriptions";
import { HomePage } from "@/features/home";
import { subscriptions, usesKey } from "@/lib/providers";
import { AppLayout } from "@/app/shell";

export const router = createHashRouter([
  {
    path: "/",
    element: <AppLayout />,
    children: [
      { index: true, element: <HomePage /> },
      { path: "service", element: <Navigate to="/settings" replace /> },
      { path: "settings", element: <ServicePage /> },
      { path: "subscriptions", element: <SubscriptionIndex /> },
      ...subscriptions.map(({ id }) => ({
        path: id,
        element: usesKey(id)
          ? <APISourcesPanel key={id} page={id} />
          : <AccountsPanel key={id} page={id} />,
      })),
      { path: "custom", element: <APISourcesPanel key="custom" page="custom" /> },
      { path: "openai", element: <Navigate to="/custom" replace /> },
      { path: "yaml", element: <Navigate to="/settings" replace /> },
    ],
  },
]);
