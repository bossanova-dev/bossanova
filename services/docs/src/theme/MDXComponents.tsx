import MDXComponents from '@theme-original/MDXComponents'
import TabItem from '@theme/TabItem'
import Tabs from '@theme/Tabs'
import { Card, Cards } from '../components/Card'
import CommandTabs from '../components/CommandTabs'
import Screenshot from '../components/Screenshot'
import TerminalDemo from '../components/TerminalDemo'

// Every page may use these without an import, so a page is plain Markdown plus
// a few tags.
export default {
  ...MDXComponents,
  Card,
  Cards,
  CommandTabs,
  Screenshot,
  TabItem,
  Tabs,
  TerminalDemo,
}
