import React from 'react'
import DocBreadcrumbs from '@theme-original/DocBreadcrumbs'
import PageActions from '../../components/PageActions'

export default function DocBreadcrumbsWithActions(): React.ReactElement {
  return (
    <div className="pageTop">
      <DocBreadcrumbs />
      <PageActions />
    </div>
  )
}
