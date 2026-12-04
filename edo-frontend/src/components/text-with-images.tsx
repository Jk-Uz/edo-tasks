import clsx from 'clsx'
import { type ClipboardEvent, Fragment, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import type { FileRef } from '@/api/types'

import { ImagePreview, fileUrl, pastedImages } from './files'

// A text keeps each pasted image as a marker, [[img:<file id>]], where it stands; the
// image itself is one of the task's files (the backend checks that).
const MARKER = /\[\[img:(\d+)\]\]/g

/** The file ids a text shows as images. */
export function imagesIn(text: string): number[] {
  return [...text.matchAll(MARKER)].map((m) => Number(m[1]))
}

type Part = { text: string } | { image: number }

/** Splits a text into text and images. An image always stands on its own line, so the line
 *  break on either side of it belongs to the image, not to an empty line of text. */
function parts(text: string): Part[] {
  const out: Part[] = []
  let last = 0
  for (const m of text.matchAll(MARKER)) {
    if (m.index > last) out.push({ text: text.slice(last, m.index) })
    out.push({ image: Number(m[1]) })
    last = m.index + m[0].length
  }
  if (last < text.length) out.push({ text: text.slice(last) })
  return out.map((p, i) => {
    if (!('text' in p)) return p
    let t = p.text
    const before = out[i - 1]
    const after = out[i + 1]
    if (before && 'image' in before && t.startsWith('\n')) t = t.slice(1)
    if (after && 'image' in after && t.endsWith('\n')) t = t.slice(0, -1)
    return { text: t }
  })
}

/** Reads the editor back into text: line breaks as \n, each image as a marker on its own line. */
function serialize(root: HTMLElement): string {
  return read(root)
    .replace(/\n?(\[\[img:\d+\]\])\n?/g, '\n$1\n')
    .replace(/^\n/, '')
    .replace(/\n$/, '')
}

function read(root: HTMLElement): string {
  let out = ''
  const walk = (n: Node) => {
    if (n.nodeType === Node.TEXT_NODE) {
      out += n.textContent ?? ''
      return
    }
    if (!(n instanceof HTMLElement)) return
    if (n.tagName === 'BR') {
      out += '\n'
      return
    }
    if (n.tagName === 'IMG') {
      if (n.dataset.file) out += `[[img:${n.dataset.file}]]`
      return
    }
    // A line the browser wrapped in its own block starts on a new line.
    const block = n !== root && (n.tagName === 'DIV' || n.tagName === 'P')
    if (block && out !== '' && !out.endsWith('\n')) out += '\n'
    n.childNodes.forEach(walk)
  }
  walk(root)
  return out
}

function imageNode(id: number, name: string): HTMLImageElement {
  const img = document.createElement('img')
  img.src = fileUrl(id)
  img.alt = name
  img.dataset.file = String(id)
  img.draggable = false
  img.className = 'my-1 block max-h-64 max-w-full rounded-control border border-line'
  return img
}

/** Fills the editor from text, building nodes (never HTML from the text itself). */
function render(root: HTMLElement, text: string, names: Map<number, string>) {
  root.replaceChildren(...parts(text).map((p) => ('text' in p ? document.createTextNode(p.text) : imageNode(p.image, names.get(p.image) ?? ''))))
}

/** A text field that shows pasted images where they are pasted (FR-001). Text pasted from
 *  elsewhere comes in as plain text. `upload` stores the pasted images and returns them;
 *  an image deleted from the text is reported through onChange like any edit. The editor
 *  reads `initial` once: give it a new `key` to load another text. */
export function TextWithImages({
  initial,
  files,
  onChange,
  upload,
  label,
  placeholder,
  invalid,
  className,
}: {
  initial: string
  files: FileRef[]
  onChange: (text: string) => void
  upload: (images: File[]) => Promise<FileRef[]>
  label: string
  placeholder?: string
  /** Shows the red frame of a required field left empty. */
  invalid?: boolean
  className?: string
}) {
  const { t } = useTranslation()
  const box = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (box.current) render(box.current, initial, new Map(files.map((f) => [f.id, f.name])))
    // Only when mounted: afterwards the editor owns its content.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const changed = () => box.current && onChange(serialize(box.current))

  const onPaste = async (e: ClipboardEvent<HTMLDivElement>) => {
    e.preventDefault()
    const images = pastedImages(e, t('files.pasted'))
    if (images.length === 0) {
      // Plain text only: no outside formatting, scripts or styles come in.
      document.execCommand('insertText', false, e.clipboardData.getData('text/plain'))
      return
    }
    // Remember where the cursor was: the upload takes a moment.
    const sel = window.getSelection()
    const at = sel && sel.rangeCount > 0 && box.current?.contains(sel.anchorNode) ? sel.getRangeAt(0).cloneRange() : null
    const added = await upload(images)
    if (!box.current || added.length === 0) return
    const range = at ?? (() => {
      const r = document.createRange()
      r.selectNodeContents(box.current!)
      r.collapse(false)
      return r
    })()
    range.deleteContents()
    for (const f of added) {
      const img = imageNode(f.id, f.name)
      range.insertNode(img)
      range.setStartAfter(img)
      range.collapse(true)
    }
    sel?.removeAllRanges()
    sel?.addRange(range)
    changed()
  }

  return (
    <div
      ref={box}
      role="textbox"
      aria-multiline="true"
      aria-label={label}
      contentEditable
      suppressContentEditableWarning
      data-placeholder={placeholder}
      aria-invalid={invalid || undefined}
      className={clsx('inp rich', invalid && 'inv', className)}
      onInput={changed}
      onPaste={(e) => void onPaste(e)}
    />
  )
}

/** A text with its images in place, for reading. A click on an image opens a larger view. */
export function TextWithImagesView({ text, files }: { text: string; files: FileRef[] }) {
  const [preview, setPreview] = useState<FileRef | null>(null)
  const byId = new Map(files.map((f) => [f.id, f]))
  return (
    <div className="whitespace-pre-wrap">
      {parts(text).map((p, i) => {
        if ('text' in p) return <Fragment key={i}>{p.text}</Fragment>
        const f = byId.get(p.image)
        // An image whose file was withdrawn or is not visible shows as the picture sign.
        if (!f) return <Fragment key={i}>🖼</Fragment>
        return (
          <button key={i} type="button" className="my-1 block" title={f.name} onClick={() => setPreview(f)}>
            <img src={fileUrl(f.id)} alt={f.name} className="max-h-64 max-w-full rounded-control border border-line" />
          </button>
        )
      })}
      {preview && <ImagePreview id={preview.id} name={preview.name} onClose={() => setPreview(null)} />}
    </div>
  )
}
