import React from 'react'
import Link from '@docusaurus/Link'

export function Cards({ children }: { children: React.ReactNode }): React.ReactElement {
  return <div className="cards">{children}</div>
}

type CardProps = { title: string; href: string; children: React.ReactNode }

export function Card({ title, href, children }: CardProps): React.ReactElement {
  return (
    <Link className="card" to={href}>
      <span className="card__title">{title}</span>
      <div className="card__text">{children}</div>
    </Link>
  )
}
