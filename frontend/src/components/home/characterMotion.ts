// One turn is shared by the model and input handlers. Frames advance in seconds,
// pointer samples and tap intervals use the browser's monotonic milliseconds.
export const fullTurn = Math.PI * 2
const maxSpeed = 2.5 * fullTurn
const limit = (value: number) => Math.max(-maxSpeed, Math.min(value, maxSpeed))

export class CharacterMotion {
  angle = 0
  speed = 0
  mode: 'idle' | 'hold' | 'drag' | 'coast' = 'idle'
  private lastDrag = 0

  boost() {
    this.mode = 'coast'
    this.speed = limit(Math.max(0, this.speed) + fullTurn * 1.12)
  }

  hold(now: number) {
    this.mode = 'hold'
    this.speed = fullTurn * 0.65
    this.lastDrag = now
  }

  drag(radians: number, now: number) {
    const seconds = Math.max(0.016, (now - this.lastDrag) / 1000)
    this.mode = 'drag'
    this.angle = (this.angle + radians) % fullTurn
    this.speed = limit(radians / seconds)
    this.lastDrag = now
  }

  release(now: number) {
    if (this.mode === 'drag' && now - this.lastDrag > 100) this.speed = 0
    this.mode = 'coast'
  }

  advance(dt: number) {
    if (this.mode === 'hold') {
      this.angle = (this.angle + this.speed * dt) % fullTurn
    } else if (this.mode === 'coast') {
      // Integrate exponentially damped motion independently of the render rate.
      const decay = Math.exp(-2.15 * dt)
      this.angle = (this.angle + this.speed * (1 - decay) / 2.15) % fullTurn
      this.speed *= decay
      if (Math.abs(this.speed) < 2.5) {
        const front = Math.round((this.angle + this.speed / 2.15) / fullTurn) * fullTurn
        this.angle += (front - this.angle) * (1 - Math.exp(-5 * dt))
        if (Math.abs(front - this.angle) < 0.012 && Math.abs(this.speed) < 0.1) this.reset()
      }
    }
    return this.angle
  }

  reset() {
    this.mode = 'idle'
    this.speed = this.angle = 0
  }
}

export const comboWindow = 1500

export class CharacterCombo {
  private last = -Infinity
  private count = 0
  private rapid = 0
  private spoken = -Infinity

  tap(now: number) {
    const gap = now - this.last
    this.last = now
    this.count = gap < comboWindow ? this.count + 1 : 1
    this.rapid = gap <= 450 ? this.rapid + 1 : 1
    const count = this.count
    const milestone = count === 20 || count === 100
    const dizzy = this.rapid === 6 || (this.rapid > 6 && now - this.spoken >= 2600)
    const speak = milestone || dizzy || (this.rapid === 3 && count < 20) ||
      count === 1 || (this.rapid < 3 && now - this.spoken >= 680)
    if (speak) this.spoken = now
    return { count, fast: this.rapid > 1, speak, dizzy, triple: this.rapid === 3 }
  }

  reset() {
    this.last = this.spoken = -Infinity
    this.rapid = this.count = 0
  }
}
