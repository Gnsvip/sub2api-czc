import {
  AnimationMixer, Box3, DirectionalLight, HemisphereLight, Mesh, MeshStandardMaterial,
  OrthographicCamera, Scene, SkinnedMesh, Texture, TextureLoader, WebGLRenderer
} from 'three'
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js'
import type { CharacterMotion } from './characterMotion'
import type { CharacterId } from './characterLines'

// Keep the player isolated from the dashboard and render only the selected character.
export interface CharacterSurface {
  renderer?: WebGLRenderer
}

export async function playCharacter(canvas: HTMLCanvasElement, url: string, signal: AbortSignal,
  surface: CharacterSurface, id: CharacterId, spin: CharacterMotion) {
  const response = await fetch(url, { signal, priority: 'low' })
  if (!response.ok) throw new Error('Character unavailable')
  const bytes = await response.arrayBuffer()
  signal.throwIfAborted()
  const loader = new GLTFLoader()
  // Embedded textures use img-src blob: under the site's CSP, without requiring connect-src blob:.
  loader.register(parser => {
    parser.textureLoader = new TextureLoader(parser.options.manager)
    return { name: 'AIFXO_embedded_textures' }
  })
  const { scene: figure, animations } = await loader.parseAsync(bytes, new URL('.', url).href)
  const scene = new Scene()
  const mixer = new AnimationMixer(figure)
  const head = figure.getObjectByName('Head')
  const gestures = {
    deepseek: ['WristR', 'Fluke'], gpt: ['WingL', 'WingR'],
    claude: ['Torso'], gemini: ['EarL', 'EarR', 'Tail0']
  }
  // Save and restore each joint after drawing so the accent never accumulates
  // or replaces a pose from the model's own animation clip.
  const joints = gestures[id].map(name => {
    const node = figure.getObjectByName(name)
    return node && { node, original: node.quaternion.clone() }
  })
  let face: Texture | null = null
  const textures = new Set<Texture>()
  figure.traverse(node => {
    if (!(node instanceof Mesh)) return
    for (const material of [node.material].flat()) {
      for (const value of Object.values(material)) {
        if (value instanceof Texture) textures.add(value)
      }
      if (material instanceof MeshStandardMaterial && material.name === 'porcelain') face = material.map
    }
  })
  let observer: ResizeObserver | undefined
  let frame = 0
  let last = 0
  let elapsed = 0
  let x = 0
  let y = 0
  let reaction = -1
  let disposed = false
  function dispose() {
    if (disposed) return
    disposed = true
    cancelAnimationFrame(frame)
    observer?.disconnect()
    mixer.stopAllAction()
    mixer.uncacheRoot(figure)
    figure.traverse(node => {
      if (node instanceof SkinnedMesh) node.skeleton.dispose()
      if (!(node instanceof Mesh)) return
      node.geometry.dispose()
      for (const material of [node.material].flat()) material.dispose()
    })
    textures.forEach(texture => {
      texture.dispose()
      if (typeof ImageBitmap !== 'undefined' && texture.image instanceof ImageBitmap) texture.image.close()
    })
    signal.removeEventListener('abort', dispose)
  }
  if (signal.aborted) { dispose(); return }
  signal.addEventListener('abort', dispose, { once: true })
  try {
    // One canvas owns one context. Retire the old scene, not the GPU state under its successor.
    const renderer = surface.renderer ??= new WebGLRenderer({ canvas, alpha: true, antialias: true, powerPreference: 'low-power' })
    if (renderer.getContext().isContextLost()) throw new Error('Character surface unavailable')
    const camera = new OrthographicCamera(-4, 4, 4, -4, 0.1, 60)
    const key = new DirectionalLight(0xfff4eb, 2.1)
    key.position.set(-4, 6, 5)
    const rim = new DirectionalLight(0xc4fffa, 2.2)
    rim.position.set(4, 4, -5)
    scene.add(figure, key, rim, new HemisphereLight(0xfffaff, 0xffefff, 1.95))
    const clip = animations[0]
    mixer.clipAction(clip).play()
    mixer.setTime(0)
    const bounds = new Box3().setFromObject(figure, true)
    const size = bounds.max.y - bounds.min.y
    const relativeHeight = id === 'deepseek' ? 0.74 : 0.82
    const tilt = head?.rotation.z ?? 0
    const resize = () => {
      const w = canvas.clientWidth
      const h = canvas.clientHeight
      if (!w || !h) return
      const height = Math.max(size / relativeHeight, (bounds.max.x - bounds.min.x) * h / w * 1.12)
      camera.top = height * 0.9
      camera.bottom = -height * 0.1
      camera.right = height * w / (2 * h)
      camera.left = -camera.right
      camera.position.set(0, bounds.min.y, 12)
      camera.updateProjectionMatrix()
      renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 1.5, 970 / w))
      renderer.setSize(w, h, false)
    }
    resize()
    observer = new ResizeObserver(resize)
    observer.observe(canvas)
    const animate = (now: number) => {
      if (disposed) return
      frame = requestAnimationFrame(animate)
      if (last && now - last < 32) return
      const dt = last ? Math.min(0.08, (now - last) / 1000) : 0
      last = now
      elapsed += dt
      const time = elapsed % clip.duration
      mixer.setTime(time)
      figure.rotation.y = spin.advance(dt)
      const progress = Math.min(1, (elapsed - reaction) / 0.72)
      const pulse = progress < 1 ? Math.sin(progress * Math.PI) : 0
      if (head) head.rotation.set(y * 0.055 + (id === 'claude' ? 0.12 * pulse : 0),
        x * 0.12, tilt + (id === 'deepseek' ? 0.15 : -0.05) * pulse)
      if (pulse) joints.forEach((joint, i) => {
        if (!joint) return
        const { node, original } = joint
        original.copy(node.quaternion)
        const side = i === 0 ? 1 : -1
        const wiggle = pulse * Math.sin(progress * Math.PI * 5)
        if (id === 'claude') node.rotateX(0.07 * pulse)
        else if (id === 'gpt') node.rotateY(side * 0.24 * pulse)
        else node.rotateZ(side * 0.19 * wiggle)
      })
      if (face) {
        const wink = Math.abs(time - 1.54) - 0.12
        const d = Math.min(wink, Math.abs(time - 3.75) - 0.12, Math.abs(time - 6.4) - 0.18)
        const pose = Math.min(3, Math.max(0, 3 - Math.floor(d / 0.04)))
        face.offset.set((pose % 2) / 2, (Math.floor(pose / 2) + (pose && d === wink ? 2 : 0)) / 4)
      }
      renderer.render(scene, camera)
      if (pulse) joints.forEach(joint => {
        if (joint) joint.node.quaternion.copy(joint.original)
      })
    }
    animate(performance.now())
    if (!renderer.info.render.calls || renderer.getContext().isContextLost()) {
      throw new Error('Character frame unavailable')
    }
    return {
      setVisible(visible: boolean) {
        cancelAnimationFrame(frame)
        last = 0
        if (visible && !disposed) frame = requestAnimationFrame(animate)
      },
      look(u: number, v: number) { x = u; y = v },
      react() { reaction = elapsed }
    }
  } catch (error) {
    dispose()
    throw error
  }
}
