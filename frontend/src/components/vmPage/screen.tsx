import { AppWindow, Camera, Maximize2, Play } from 'lucide-react'
import React, { useEffect, useRef, useState } from 'react'
import { VMThumbnail } from '../../types'
import { Tip } from '../../ui/controls'
import { api } from '../../wails'

/**
 * Screen thumbnail (thumbnail_flow.go): a fresh frame every 15 s while the VM
 * runs, otherwise the last frame saved. Skipped while this window is hidden;
 * the backend also skips it while the VM's own window is in front.
 */
export function useVMThumbnail(driverID: string, name: string, running: boolean, thumbnails: boolean): VMThumbnail | null {
  const [thumb, setThumb] = useState<VMThumbnail | null>(null)
  useEffect(() => { setThumb(null) }, [driverID, name])
  useEffect(() => {
    if (!thumbnails) return
    let live = true
    const pull = () => {
      if (document.hidden) return
      api.GetVMThumbnail(driverID, name)
        .then((t) => { if (live && t?.data_url) setThumb(t) })
        .catch((e) => console.warn('[vm] GetVMThumbnail failed:', e))
    }
    pull()
    const timer = running ? window.setInterval(pull, 15000) : undefined
    return () => { live = false; if (timer) window.clearInterval(timer) }
  }, [driverID, name, running, thumbnails])
  return thumb
}

/**
 * Studio Display hardware mockup (Redesign v2.5): machined aluminum rim, 9px
 * black glass bezel, camera dot, 16:10 live/dimmed desktop canvas with subtle
 * dark glass hover controls (Screenshot & Fullscreen), and tapered aluminum stand.
 */
export const VMScreen: React.FC<{
  thumb: VMThumbnail | null
  art: React.ReactNode
  running: boolean
  startLabel: string
  showLabel: string
  shotLabel: string
  fullscreenLabel?: string
  onStart?: () => void
  onShow?: () => void
  onScreenshot?: () => void
  onFullscreen?: () => void
}> = ({
  thumb,
  art,
  running,
  startLabel,
  showLabel,
  shotLabel,
  fullscreenLabel,
  onStart,
  onShow,
  onScreenshot,
  onFullscreen,
}) => {
  const prev = useRef<string>('')
  const shown = thumb?.data_url ?? ''
  const under = prev.current !== shown ? prev.current : ''
  useEffect(() => { prev.current = shown }, [shown])

  const act = onShow ?? onStart
  const hasHoverDock = running && (onScreenshot || onFullscreen)

  return (
    <div
      className={`vm-display-unit${act ? ' is-actionable' : ''}`}
      onClick={act}
      title={onShow ? showLabel : onStart ? startLabel : undefined}
    >
      <div className="vm-display-chassis">
        <span className="vm-display-camera" aria-hidden="true" />
        <div
          className={`vm-screen${running ? ' is-live' : ' is-idle'}`}
          style={shown && under ? { backgroundImage: `url(${under})` } : undefined}
        >
          {shown ? <img key={thumb?.captured_at} className="vm-screen-img" src={shown} alt="" draggable={false} /> : art}

          {!running && onStart && (
            <span className="vm-screen-play" aria-hidden="true">
              <Play size={18} fill="currentColor" />
            </span>
          )}

          {running && onShow && !hasHoverDock && (
            <span className="vm-screen-chip" aria-hidden="true">
              <AppWindow size={13} /> {showLabel}
            </span>
          )}

          {hasHoverDock && (
            <div className="vm-canvas-hover-bar" onClick={(e) => e.stopPropagation()}>
              {onScreenshot && (
                <Tip label={shotLabel} side="top">
                  <button type="button" className="vm-canvas-hover-btn" aria-label={shotLabel} onClick={onScreenshot}>
                    <Camera size={13} aria-hidden="true" />
                  </button>
                </Tip>
              )}
              {onFullscreen && fullscreenLabel && (
                <Tip label={fullscreenLabel} side="top">
                  <button type="button" className="vm-canvas-hover-btn" aria-label={fullscreenLabel} onClick={onFullscreen}>
                    <Maximize2 size={13} aria-hidden="true" />
                  </button>
                </Tip>
              )}
            </div>
          )}
        </div>
      </div>

      <div className="vm-display-stand-neck" aria-hidden="true">
        <span className="vm-display-stand-chin" />
      </div>
      <div className="vm-display-stand-foot" aria-hidden="true" />
    </div>
  )
}
