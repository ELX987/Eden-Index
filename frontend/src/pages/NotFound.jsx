import { Link } from 'react-router-dom'

export default function NotFound() {
  return (
    <div className="empty">
      <h1>Lost in a wormhole</h1>
      <p>This page doesn&apos;t exist. <Link to="/">Back to the dashboard</Link></p>
    </div>
  )
}
