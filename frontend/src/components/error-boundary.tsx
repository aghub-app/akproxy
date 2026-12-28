import { CircleAlert } from "kubai-icons-react/duotone";
import { Component, type ErrorInfo, type ReactNode } from "react";
import { useRouteError } from "react-router";
import { Button } from "@/components/ui/button";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { formatAppError } from "@/lib/errors";
import { currentLocale, translate } from "@/lib/i18n";

function ErrorFallbackView({ error, onReset }: { error: unknown; onReset?: () => void }) {
  const locale = currentLocale();
  const t = (source: string) => translate(source, locale);
  const formatted = formatAppError(error, locale);
  const detail = error instanceof Error ? error.message : typeof error === "string" ? error : formatted.detail;

  return (
    <div className="flex h-full min-h-0 flex-1 flex-col items-center justify-center bg-background p-6 text-foreground">
      <Empty>
        <EmptyHeader>
          <EmptyMedia>
            <CircleAlert size={40} trigger="none" className="text-destructive-foreground" />
          </EmptyMedia>
          <EmptyTitle>{t("页面遇到一点问题")}</EmptyTitle>
          <EmptyDescription>
            {detail && detail !== "操作失败" ? detail : formatted.title}
          </EmptyDescription>
        </EmptyHeader>
        <div className="empty-actions">
          <Button
            onClick={() => {
              if (onReset) onReset();
              else window.location.reload();
            }}
          >
            {t("重新加载")}
          </Button>
          <Button
            variant="outline"
            onClick={() => {
              window.location.hash = "#/";
              if (onReset) onReset();
              else window.location.reload();
            }}
          >
            {t("返回接入")}
          </Button>
        </div>
      </Empty>
    </div>
  );
}

type BoundaryState = { error: unknown };

export class AppErrorBoundary extends Component<{ children: ReactNode }, BoundaryState> {
  state: BoundaryState = { error: null };

  static getDerivedStateFromError(error: unknown): BoundaryState {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error("Unhandled UI error:", error, info.componentStack);
  }

  render() {
    if (this.state.error !== null) {
      return (
        <ErrorFallbackView
          error={this.state.error}
          onReset={() => this.setState({ error: null })}
        />
      );
    }
    return this.props.children;
  }
}

export function RouteErrorFallback() {
  const error = useRouteError();
  return <ErrorFallbackView error={error} />;
}
