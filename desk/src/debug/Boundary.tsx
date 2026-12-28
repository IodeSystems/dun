// A React error boundary around each tile's body (App.tsx) and the desk
// as a whole (main.tsx): what failed to render is shown in its place, with
// Try again, instead of a blank page; the error goes to the debug panel's
// Errors and, where the server has a tracker, to it (reports.ts). With a
// fallback it draws that in place instead, quietly: the ask layer's
// (asklayer.tsx), whose failure leaves the base desk as it is.

import { Component, type ErrorInfo, type ReactNode } from "react";
import { rec } from "./recorder";
import { reportBoundary } from "./reports";

interface Props {
  where: string;
  children: ReactNode;
  /** Drawn in place of what failed (null: nothing), with no Try again. */
  fallback?: ReactNode;
  /** Told of the failure, once it is caught. */
  onError?: (e: Error) => void;
  /** Run by Try again, before it draws again. */
  onReset?: () => void;
  /** What the failure is drawn in (a phone's framed window: a shell with its title, so the menu stays). */
  wrap?: (failed: ReactNode) => ReactNode;
}

export class Boundary extends Component<Props, { error: Error | null }> {
  state = { error: null as Error | null };

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    rec.error("boundary", `${this.props.where}: ${error?.message ?? String(error)}`, (error?.stack ?? "") + (info.componentStack ? "\n" + info.componentStack : ""));
    reportBoundary(error);
    this.props.onError?.(error);
  }

  render() {
    if (!this.state.error) return this.props.children;
    if (this.props.fallback !== undefined) return this.props.fallback;
    const failed = (
      <div className="pane boundary" role="alert">
        <p>
          <strong>This part of the desk failed to show.</strong>
        </p>
        <p className="mono small err">{this.state.error.message}</p>
        <p className="small muted">The debug panel (Ctrl K, "Debug panel") has the details.</p>
        <button
          type="button"
          onClick={() => {
            this.props.onReset?.();
            this.setState({ error: null });
          }}
        >
          Try again
        </button>
      </div>
    );
    return this.props.wrap ? this.props.wrap(failed) : failed;
  }
}
