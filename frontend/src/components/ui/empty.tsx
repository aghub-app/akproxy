import * as React from "react";
import { cn } from "@/lib/utils";

export type EmptySize = "page" | "panel" | "card";

const EmptySizeContext = React.createContext<EmptySize>("page");

const emptySizeClassNames: Record<EmptySize, string> = {
  page: "empty-state page-start min-w-0 flex-1 text-balance",
  panel: "flex min-w-0 flex-1 flex-col items-center justify-center gap-3 px-4 py-12 text-center text-balance",
  card: "flex min-w-0 flex-col items-center justify-center gap-2 px-4 py-8 text-center text-balance",
};

export function Empty({
  className,
  size = "page",
  ...props
}: React.ComponentProps<"div"> & { size?: EmptySize }): React.ReactElement {
  return (
    <EmptySizeContext.Provider value={size}>
      <div
        className={cn(emptySizeClassNames[size], className)}
        data-size={size}
        data-slot="empty"
        {...props}
      />
    </EmptySizeContext.Provider>
  );
}

export function EmptyHeader({
  className,
  ...props
}: React.ComponentProps<"div">): React.ReactElement {
  return (
    <div
      className={cn(
        "flex max-w-sm flex-col items-center text-center",
        className,
      )}
      data-slot="empty-header"
      {...props}
    />
  );
}

export function EmptyMedia({
  className,
  ...props
}: React.ComponentProps<"div">): React.ReactElement {
  return (
    <div
      aria-hidden="true"
      className={cn(
        "flex shrink-0 items-center justify-center bg-transparent [&_svg]:pointer-events-none [&_svg]:shrink-0",
        className,
      )}
      data-slot="empty-media"
      {...props}
    />
  );
}

export function EmptyTitle({
  className,
  ...props
}: React.ComponentProps<"div">): React.ReactElement {
  const size = React.useContext(EmptySizeContext);
  return (
    <div
      className={cn(size === "page" ? "page-title" : "field-label", className)}
      data-slot="empty-title"
      {...props}
    />
  );
}

export function EmptyDescription({
  className,
  ...props
}: React.ComponentProps<"p">): React.ReactElement {
  return (
    <p
      className={cn(
        "text-muted-foreground text-sm [&>a:hover]:text-primary [&>a]:underline [&>a]:underline-offset-4 [[data-slot=empty-title]+&]:mt-1",
        className,
      )}
      data-slot="empty-description"
      {...props}
    />
  );
}

export function EmptyContent({
  className,
  ...props
}: React.ComponentProps<"div">): React.ReactElement {
  return (
    <div
      className={cn(
        "flex w-full min-w-0 max-w-sm flex-col items-center gap-4 text-balance text-sm",
        className,
      )}
      data-slot="empty-content"
      {...props}
    />
  );
}
