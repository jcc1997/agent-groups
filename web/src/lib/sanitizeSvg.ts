/**
 * Whitelist sanitizer for mermaid-rendered SVG.
 *
 * Mermaid already runs with `securityLevel: 'strict'`, but its output is
 * assembled from diagram source and inserted as trusted DOM; this module adds
 * an independent allowlist so a mermaid parser/version regression cannot inject
 * scripts, event handlers, foreignObject/HTML, external images or javascript:
 * URLs. The returned element is built with createElementNS (never innerHTML).
 */

const SVG_NS = 'http://www.w3.org/2000/svg'
const XLINK_NS = 'http://www.w3.org/1999/xlink'
const MAX_DEPTH = 64

const ALLOWED_TAGS = new Set([
  'svg',
  'g',
  'defs',
  'title',
  'desc',
  'symbol',
  'use',
  'marker',
  'path',
  'rect',
  'circle',
  'ellipse',
  'line',
  'polyline',
  'polygon',
  'text',
  'tspan',
  'textpath',
  'lineargradient',
  'radialgradient',
  'stop',
  'clippath',
  'mask',
  'pattern',
  'filter',
  'fegaussianblur',
  'feoffset',
  'feblend',
  'fecolormatrix',
  'fecomponenttransfer',
  'fecomposite',
  'feflood',
  'femerge',
  'femergenode',
  'femorphology',
  'fedropshadow',
  'feturbulence',
  'fedisplacementmap',
  'fefunca',
  'fefuncb',
  'fefuncg',
  'fefuncr',
  'fediffuselighting',
  'fespecularlighting',
  'fedistantlight',
  'fepointlight',
  'fespotlight',
  'feboxblur',
])

const ALLOWED_ATTRS = new Set([
  'id',
  'class',
  'style',
  'transform',
  'transform-origin',
  'fill',
  'fill-opacity',
  'fill-rule',
  'stroke',
  'stroke-width',
  'stroke-opacity',
  'stroke-linecap',
  'stroke-linejoin',
  'stroke-dasharray',
  'stroke-dashoffset',
  'stroke-miterlimit',
  'opacity',
  'color',
  'font-family',
  'font-size',
  'font-weight',
  'font-style',
  'font-variant',
  'letter-spacing',
  'word-spacing',
  'text-anchor',
  'dominant-baseline',
  'alignment-baseline',
  'text-decoration',
  'white-space',
  'xml:space',
  'xml:lang',
  'x',
  'y',
  'x1',
  'y1',
  'x2',
  'y2',
  'cx',
  'cy',
  'r',
  'rx',
  'ry',
  'width',
  'height',
  'd',
  'points',
  'viewBox',
  'preserveAspectRatio',
  'marker-start',
  'marker-mid',
  'marker-end',
  'markerWidth',
  'markerHeight',
  'markerUnits',
  'refX',
  'refY',
  'orient',
  'clip-path',
  'clip-rule',
  'mask',
  'filter',
  'flood-color',
  'flood-opacity',
  'lighting-color',
  'offset',
  'stop-color',
  'stop-opacity',
  'gradientUnits',
  'gradientTransform',
  'spreadMethod',
  'patternUnits',
  'patternContentUnits',
  'patternTransform',
  'clipPathUnits',
  'maskUnits',
  'maskContentUnits',
  'filterUnits',
  'primitiveUnits',
  'stdDeviation',
  'in',
  'in2',
  'result',
  'mode',
  'values',
  'type',
  'operator',
  'k1',
  'k2',
  'k3',
  'k4',
  'radius',
  'tableValues',
  'slope',
  'intercept',
  'amplitude',
  'exponent',
  'baseFrequency',
  'numOctaves',
  'seed',
  'scale',
  'xChannelSelector',
  'yChannelSelector',
  'dx',
  'dy',
  'rotate',
  'textLength',
  'lengthAdjust',
  'startOffset',
  'method',
  'spacing',
  'side',
  'vector-effect',
  'shape-rendering',
  'paint-order',
  'pointer-events',
  'visibility',
  'display',
  'overflow',
  'role',
  'aria-label',
])

function isSafeValue(value: string): boolean {
  const lower = value.toLowerCase()
  const compact = lower.replace(/\s+/g, '')
  if (
    compact.includes('javascript:') ||
    compact.includes('vbscript:') ||
    compact.includes('data:text/html') ||
    compact.includes('expression(') ||
    compact.includes('-moz-binding') ||
    lower.includes('@import')
  ) {
    return false
  }
  if (lower.includes('url(')) {
    // Only same-document references such as url(#arrow) are allowed.
    const remaining = lower.replace(/url\(\s*(['"]?)#[^)'"]*\1\s*\)/g, '')
    if (remaining.includes('url(')) return false
  }
  return true
}

function isAllowedAttr(name: string, value: string): boolean {
  const lowerName = name.toLowerCase()
  if (lowerName.startsWith('on')) return false
  if (name === 'href' || name === 'xlink:href') {
    return /^#[A-Za-z0-9_.:-]+$/.test(value.trim())
  }
  if (!(ALLOWED_ATTRS.has(name) || /^data-[a-z0-9-]+$/i.test(name) || /^aria-[a-z0-9-]+$/i.test(name))) {
    return false
  }
  return isSafeValue(value)
}

function sanitizeElement(source: Element, doc: Document, depth: number): Element | null {
  if (depth > MAX_DEPTH) return null
  const tag = source.localName
  if (!ALLOWED_TAGS.has(tag.toLowerCase())) return null
  const out = doc.createElementNS(SVG_NS, tag)
  for (const attr of Array.from(source.attributes)) {
    if (!isAllowedAttr(attr.name, attr.value)) continue
    if (attr.name === 'xlink:href') {
      out.setAttributeNS(XLINK_NS, 'xlink:href', attr.value.trim())
    } else {
      out.setAttribute(attr.name, attr.value)
    }
  }
  for (const child of Array.from(source.childNodes)) {
    if (child.nodeType === 3 /* Text */) {
      out.appendChild(doc.createTextNode(child.nodeValue ?? ''))
    } else if (child.nodeType === 1 /* Element */) {
      const safeChild = sanitizeElement(child as Element, doc, depth + 1)
      if (safeChild) out.appendChild(safeChild)
    }
  }
  return out
}

function parseSvgRoot(svg: string): Element | null {
  try {
    const xml = new DOMParser().parseFromString(svg, 'image/svg+xml')
    const root = xml.documentElement
    if (root && root.localName.toLowerCase() === 'svg' && !xml.querySelector('parsererror')) {
      return root
    }
  } catch {
    // Fall through to the HTML parser for slightly malformed markup.
  }
  try {
    const html = new DOMParser().parseFromString(svg, 'text/html')
    return html.querySelector('svg')
  } catch {
    return null
  }
}

/** Sanitize one SVG document string into a fresh SVG element, or null. */
export function sanitizeSvg(svg: string, doc: Document = document): SVGSVGElement | null {
  if (!svg || !svg.trim()) return null
  const root = parseSvgRoot(svg)
  if (!root || root.localName.toLowerCase() !== 'svg') return null
  return sanitizeElement(root, doc, 0) as SVGSVGElement | null
}
