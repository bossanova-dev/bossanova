import React, { useEffect, useRef } from 'react'
import 'asciinema-player/dist/bundle/asciinema-player.css'

type TerminalDemoProps = {
  src: string
  /** What happens in the recording, for people who cannot see it and for agents. */
  title: string
  cols?: number
  rows?: number
  speed?: number
  idleTimeLimit?: number
}

type AsciinemaPlayerModule = {
  create: (
    src: string,
    element: HTMLElement,
    options: Record<string, unknown>,
  ) => { dispose?: () => void }
}

export default function TerminalDemo({
  src,
  title,
  cols,
  rows,
  speed = 1.2,
  idleTimeLimit = 1,
}: TerminalDemoProps): React.ReactElement {
  const ref = useRef<HTMLDivElement>(null)

  useEffect(() => {
    let cancelled = false
    let player: { dispose?: () => void } | undefined

    async function mount() {
      const el = ref.current
      if (!el) return

      const AsciinemaPlayer = (await import('asciinema-player')) as AsciinemaPlayerModule

      if (cancelled) return

      player = AsciinemaPlayer.create(src, el, {
        autoPlay: !window.matchMedia('(prefers-reduced-motion: reduce)').matches,
        loop: true,
        controls: false,
        poster: 'npt:0:02',
        fit: 'width',
        cols,
        rows,
        speed,
        idleTimeLimit,
        terminalFontFamily: '"Geist Mono", ui-monospace, "SF Mono", Menlo, monospace',
      })
    }

    mount()

    return () => {
      cancelled = true
      player?.dispose?.()
    }
  }, [cols, idleTimeLimit, rows, speed, src])

  return (
    <figure className="shot">
      <div className="terminalDemo" role="img" aria-label={title} ref={ref} />
    </figure>
  )
}
