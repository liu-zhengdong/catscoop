import { Component, type ErrorInfo, type ReactNode } from "react";

interface ErrorBoundaryProps {
  resetKey?: string;
  label?: string;
  children: ReactNode;
}

interface ErrorBoundaryState {
  error: Error | null;
}

export class ErrorBoundary extends Component<ErrorBoundaryProps, ErrorBoundaryState> {
  state: ErrorBoundaryState = { error: null };

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return { error };
  }

  componentDidUpdate(prevProps: ErrorBoundaryProps) {
    if (this.state.error && prevProps.resetKey !== this.props.resetKey) {
      this.setState({ error: null });
    }
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error(`[CatScoop:${this.props.label || "view"}] render error:`, error, info.componentStack);
  }

  render() {
    if (!this.state.error) return this.props.children;
    return (
      <div className="card card-pad empty-state" role="alert" style={{ padding: "28px 20px" }}>
        <div style={{ fontSize: 14, fontWeight: 620, color: "var(--danger-ink)", marginBottom: 6 }}>
          {this.props.label ? `${this.props.label} 渲染异常` : "当前视图渲染异常"}
        </div>
        <div className="mono" style={{ fontSize: 12, color: "var(--ink-3)", marginBottom: 14, wordBreak: "break-word" }}>
          {this.state.error.message || "未知渲染错误"}
        </div>
        <button className="pill-btn" onClick={() => this.setState({ error: null })}>
          重试渲染
        </button>
      </div>
    );
  }
}
