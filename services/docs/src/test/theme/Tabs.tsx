import React from 'react'
import type { TabItemProps } from './TabItem'

/**
 * Test double for Docusaurus's `@theme/Tabs`.
 *
 * The real module only resolves inside a Docusaurus build, so `vitest.config.ts`
 * aliases `@theme/Tabs` here. It draws every tab and every panel: which one is
 * open is Docusaurus's business, not ours to test.
 */
export type TabsProps = {
  groupId?: string
  className?: string
  children?: React.ReactNode
}

export default function Tabs({ children }: TabsProps): React.ReactElement {
  const items = React.Children.toArray(children).filter((child) =>
    React.isValidElement<TabItemProps>(child),
  )
  return (
    <div>
      <ul role="tablist">
        {items.map((item) => (
          <li key={item.props.value} role="tab" {...item.props.attributes}>
            {item.props.label}
          </li>
        ))}
      </ul>
      {items}
    </div>
  )
}
