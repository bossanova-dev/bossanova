import React from 'react'
import sizes from '../lib/shotSizes.json'

export type ScreenshotProps = {
  /** Name in `static/img/app/`, without `-light.webp` or `-dark.webp`. */
  src: keyof typeof sizes
  /** What the picture shows, for people who cannot see it and for agents. */
  alt: string
  caption?: string
  kind?: 'window' | 'wide' | 'phone' | 'watch'
}

/** A picture of an app, in the theme the reader uses. */
export default function Screenshot(props: ScreenshotProps): React.ReactElement {
  const { src, alt, caption, kind = 'window' } = props
  const size = sizes[src]
  if (!size) throw new Error(`no picture named ${src} in static/img/app`)
  const [width, height] = size
  const image = (theme: 'light' | 'dark') => (
    <img
      className={`shot__${theme}`}
      src={`/img/app/${src}-${theme}.webp`}
      alt={alt}
      width={width}
      height={height}
      loading="lazy"
    />
  )
  return (
    <figure className={`shot shot--${kind}`}>
      <div className="shot__stage">
        {image('light')}
        {image('dark')}
      </div>
      {caption ? <figcaption>{caption}</figcaption> : null}
    </figure>
  )
}
