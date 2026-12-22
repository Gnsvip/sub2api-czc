// Only formatted, shareable text reaches the renderer. Never capture the admin DOM.
export interface OrderImageData {
  site: string
  title: string
  status: string
  contentLabel: string
  content: string
  amountLabel: string
  amount: string
  fields: [string, string][]
}

export function maskedOrderNumber(value: string): string {
  return value.length > 6 ? '•••• ' + value.slice(-6) : '••••'
}

export function drawOrderImage(data: OrderImageData): HTMLCanvasElement {
  const canvas = document.createElement('canvas')
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('Canvas unavailable')

  const width = 440
  const inset = 28
  const right = width - inset
  const green = '#047857'
  const ink = '#172c28'
  const muted = '#586b67'
  const font = (size: number, weight = 400) =>
    `${weight} ${size}px system-ui, "PingFang SC", "Microsoft YaHei", sans-serif`

  // Use the actual font metrics so long custom names are never truncated.
  const wrap = (text: string, maxWidth: number, face: string) => {
    ctx.font = face
    const lines: string[] = []
    let line = ''
    for (const ch of text) {
      if (line && ctx.measureText(line + ch).width > maxWidth) {
        lines.push(line)
        line = ''
      }
      line += ch
    }
    lines.push(line)
    return lines
  }

  const titleLines = wrap(data.content, right - inset, font(21, 650))
  const rows = data.fields.map(([label, value]) => ({
    label, lines: wrap(value, 240, font(14, 500)),
  }))
  const amountY = 127 + titleLines.length * 30
  const fieldsY = amountY + 62
  const height = fieldsY + rows.reduce((sum, row) => sum + 14 + row.lines.length * 21, 0) + 10
  canvas.width = width * 3
  canvas.height = height * 3
  ctx.scale(3, 3)
  ctx.fillStyle = '#ffffff'
  ctx.fillRect(0, 0, width, height)
  ctx.fillStyle = '#e9f8f1'
  ctx.fillRect(0, 0, width, 68)
  ctx.fillStyle = green
  ctx.fillRect(0, 0, width, 4)
  ctx.font = font(18, 700)
  ctx.fillText(data.site, inset, 32, 212)
  ctx.font = font(12, 500)
  ctx.fillText(data.title, inset, 52, 212)
  ctx.textAlign = 'right'
  ctx.fillStyle = ink
  ctx.font = font(15, 600)
  ctx.fillText(data.status, right, 41, 164)
  ctx.textAlign = 'left'
  ctx.font = font(13)
  ctx.fillStyle = muted
  ctx.fillText(data.contentLabel, inset, 97)
  ctx.fillStyle = ink
  ctx.font = font(21, 650)
  titleLines.forEach((line, i) => ctx.fillText(line, inset, 125 + i * 30))
  ctx.fillStyle = muted
  ctx.font = font(14)
  ctx.fillText(data.amountLabel, inset, amountY + 5, 137)
  ctx.textAlign = 'right'
  ctx.fillStyle = green
  ctx.font = font(25, 700)
  ctx.fillText(data.amount, right, amountY + 6, 240)
  ctx.strokeStyle = '#cdded7'
  ctx.setLineDash([4, 4])
  ctx.beginPath()
  ctx.moveTo(inset, amountY + 28)
  ctx.lineTo(right, amountY + 28)
  ctx.stroke()
  let y = fieldsY
  for (const { label, lines } of rows) {
    ctx.textAlign = 'left'
    ctx.font = font(14)
    ctx.fillStyle = muted
    ctx.fillText(label, inset, y, 133)
    ctx.textAlign = 'right'
    ctx.font = font(14, 500)
    ctx.fillStyle = ink
    for (const line of lines) {
      ctx.fillText(line, right, y)
      y += 21
    }
    y += 14
  }
  return canvas
}
