import { Component, ErrorInfo, ReactNode } from "react";
import { CopyButton } from "./CopyButton";

interface Props {
  children: ReactNode;
  /** What stopped working, for example "This view stopped working" */
  fallbackTitle?: string;
}

interface State {
  error: Error | null;
  componentStack: string;
}

export class ErrorBoundary extends Component<Props, State> {
  public state: State = { error: null, componentStack: "" };

  public static getDerivedStateFromError(error: Error): Partial<State> {
    return { error };
  }

  public componentDidCatch(error: Error, errorInfo: ErrorInfo) {
    console.error("[CRITICAL-UI-ERROR] Unhandled component error caught by ErrorBoundary:", error, errorInfo);
    this.setState({ componentStack: errorInfo.componentStack || "" });
  }

  public render() {
    const { error, componentStack } = this.state;
    if (!error) return this.props.children;

    const details = `${error.stack || error.message}\n\nComponent stack:${componentStack}`;
    return (
      <div role="alert" className="max-w-2xl mx-auto p-8 text-xs text-slate-300 space-y-4">
        <h2 className="text-sm font-semibold text-slate-100">
          {this.props.fallbackTitle || "Kermitt stopped working"}
        </h2>
        <p className="font-mono text-rose-400 break-words select-text">{error.message}</p>
        <div className="flex flex-wrap gap-2">
          <button
            type="button"
            onClick={() => this.setState({ error: null, componentStack: "" })}
            className="btn btn-primary"
          >
            Try again
          </button>
          <button type="button" onClick={() => window.location.reload()} className="btn">
            Reload Kermitt
          </button>
          <CopyButton text={details} label="Copy error" className="btn" />
        </div>
        <details>
          <summary className="cursor-pointer text-slate-400">Show details</summary>
          <pre className="mt-2 p-3 rounded-lg bg-slate-900 font-mono text-[11px] whitespace-pre-wrap break-words max-h-80 overflow-y-auto select-text">
            {details}
          </pre>
        </details>
      </div>
    );
  }
}
