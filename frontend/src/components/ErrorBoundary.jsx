import { Component } from 'react'

// ErrorBoundary keeps a crashing page from blanking the whole app. Layout
// keys it by route so navigating away recovers.
export default class ErrorBoundary extends Component {
  state = { error: null }

  static getDerivedStateFromError(error) {
    return { error }
  }

  componentDidCatch(error, info) {
    console.error('Page crashed:', error, info?.componentStack)
  }

  render() {
    if (!this.state.error) return this.props.children
    return (
      <div className="notice error" role="alert">
        <b>This page hit an error.</b> {String(this.state.error?.message ?? this.state.error)}
        <div className="row" style={{ marginTop: 10 }}>
          <button onClick={() => this.setState({ error: null })}>Try again</button>
          <button className="ghost" onClick={() => window.location.reload()}>Reload</button>
        </div>
      </div>
    )
  }
}
