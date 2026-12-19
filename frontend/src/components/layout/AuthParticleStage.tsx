import { useEffect, useRef, useState, type RefObject } from 'react'
import {
  AdditiveBlending,
  BufferAttribute,
  Color,
  DoubleSide,
  GLSL3,
  InstancedBufferAttribute,
  InstancedBufferGeometry,
  Mesh,
  NormalBlending,
  OrthographicCamera,
  Scene,
  ShaderMaterial,
  Vector2,
  Vector4,
  WebGLRenderer,
} from 'three'
import { useUIStore } from '@/stores/uiStore'
import {
  computeFieldScale,
  createElasticFieldState,
  recordPointerMove,
  shiftElasticChain,
  snapElasticChain,
  spawnClickRipple,
  STATIC_TIME,
  stepElasticField,
} from './authParticlePhysics'
import {
  AUTH_PARTICLE_FRAGMENT_SHADER,
  AUTH_PARTICLE_VERTEX_SHADER,
  buildElasticFieldGeometry,
  MAX_CLICK_RIPPLES,
} from './authParticleShaders'

export interface AuthParticleStageProps {
  cardRef: RefObject<HTMLDivElement | null>
  pulseNonce?: number
}

function readThemeColors(): { colorA: Color; colorB: Color; colorC: Color; dust: Color } {
  const style = window.getComputedStyle(document.documentElement)
  const get = (name: string) => style.getPropertyValue(name).trim()
  const primary = get('--app-primary')
  const secondary = get('--app-accent-secondary') || primary
  const info = get('--app-chart-updates') || get('--app-info') || secondary
  const dustRaw = get('--app-fg-faint') || primary

  const safeColor = (value: string, fallback?: Color): Color => {
    const col = new Color()
    if (!value) return fallback ? fallback.clone() : col
    try {
      col.set(value)
      return col
    } catch {
      return fallback ? fallback.clone() : col
    }
  }

  const colorA = safeColor(primary)
  const colorB = safeColor(secondary, colorA)
  const colorC = safeColor(info, colorB)
  const dust = safeColor(dustRaw, colorA)
  return { colorA, colorB, colorC, dust }
}

function isInteractiveClickTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false
  return Boolean(
    target.closest(
      'button, a, input, textarea, select, label, [role="button"], [role="dialog"], [data-radix-popper-content-wrapper]',
    ),
  )
}

export default function AuthParticleStage({ cardRef, pulseNonce = 0 }: AuthParticleStageProps) {
  const hostRef = useRef<HTMLDivElement | null>(null)
  const theme = useUIStore((s) => s.theme)
  const accent = useUIStore((s) => s.accent)
  const [webglUnavailable, setWebglUnavailable] = useState(false)

  const targetColorsRef = useRef<{ a: Color; b: Color; c: Color; dust: Color; isDark: boolean } | null>(null)
  const pulseTriggerRef = useRef<(() => void) | null>(null)

  useEffect(() => {
    if (typeof window === 'undefined' || typeof document === 'undefined') return
    const { colorA, colorB, colorC, dust } = readThemeColors()
    targetColorsRef.current = { a: colorA, b: colorB, c: colorC, dust, isDark: theme === 'dark' }
  }, [theme, accent])

  useEffect(() => {
    if (pulseNonce > 0) pulseTriggerRef.current?.()
  }, [pulseNonce])

  useEffect(() => {
    const host = hostRef.current
    if (!host || typeof window === 'undefined') return

    const canvas = document.createElement('canvas')
    canvas.className = 'block h-full w-full'
    const gl = canvas.getContext('webgl2', {
      alpha: true,
      premultipliedAlpha: false,
      antialias: true,
      depth: false,
      stencil: false,
      powerPreference: 'high-performance',
    })
    if (!gl) {
      setWebglUnavailable(true)
      return
    }

    let renderer: WebGLRenderer
    try {
      renderer = new WebGLRenderer({
        canvas,
        context: gl,
        alpha: true,
        premultipliedAlpha: false,
        antialias: true,
        powerPreference: 'high-performance',
      })
    } catch {
      setWebglUnavailable(true)
      return
    }

    host.appendChild(canvas)

    const initialW = Math.max(host.clientWidth, window.innerWidth || 1024)
    const initialH = Math.max(host.clientHeight, window.innerHeight || 768)
    renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, initialW <= 640 ? 1.5 : 2))
    renderer.setSize(initialW, initialH, false)
    renderer.setClearColor(0x000000, 0)

    const field = createElasticFieldState(initialW, initialH)
    const camera = new OrthographicCamera(-1, 1, 1, -1, -1, 1)
    const scene = new Scene()

    const built = buildElasticFieldGeometry(initialW <= 640)
    const geometry = new InstancedBufferGeometry()
    geometry.setAttribute(
      'position',
      new BufferAttribute(new Float32Array([-1, -1, 0, 1, -1, 0, -1, 1, 0, -1, 1, 0, 1, -1, 0, 1, 1, 0]), 3),
    )
    geometry.setAttribute('aNode', new InstancedBufferAttribute(built.nodes, 4))
    geometry.instanceCount = built.count

    const initialColors = readThemeColors()
    const isInitiallyDark = useUIStore.getState().theme === 'dark'
    targetColorsRef.current = {
      a: initialColors.colorA.clone(),
      b: initialColors.colorB.clone(),
      c: initialColors.colorC.clone(),
      dust: initialColors.dust.clone(),
      isDark: isInitiallyDark,
    }

    const rippleUniforms = Array.from({ length: MAX_CLICK_RIPPLES }, () => new Vector4(0, 0, 99, 0))
    const material = new ShaderMaterial({
      glslVersion: GLSL3,
      vertexShader: AUTH_PARTICLE_VERTEX_SHADER,
      fragmentShader: AUTH_PARTICLE_FRAGMENT_SHADER,
      side: DoubleSide,
      transparent: true,
      depthTest: false,
      depthWrite: false,
      blending: isInitiallyDark ? AdditiveBlending : NormalBlending,
      uniforms: {
        uSize: { value: new Vector2(initialW, initialH) },
        uTime: { value: STATIC_TIME },
        uC0: { value: new Vector2(field.c0.x, field.c0.y) },
        uC1: { value: new Vector2(field.c1.x, field.c1.y) },
        uC2: { value: new Vector2(field.c2.x, field.c2.y) },
        uScale: { value: computeFieldScale(field) },
        uEnergy: { value: 0 },
        uIsDark: { value: isInitiallyDark ? 1 : 0 },
        uIntro: { value: 0 },
        uCardCenter: { value: new Vector2(field.cardCenter.x, field.cardCenter.y) },
        uCardHalfSize: { value: new Vector2(field.cardHalfSize.x, field.cardHalfSize.y) },
        uRipples: { value: rippleUniforms },
        uColorA: { value: initialColors.colorA.clone() },
        uColorB: { value: initialColors.colorB.clone() },
        uColorC: { value: initialColors.colorC.clone() },
        uDustColor: { value: initialColors.dust.clone() },
      },
    })

    const mesh = new Mesh(geometry, material)
    mesh.frustumCulled = false
    scene.add(mesh)

    const measureCard = () => {
      const el = cardRef.current
      if (!el) return
      const rect = el.getBoundingClientRect()
      if (rect.width <= 0 || rect.height <= 0) return
      field.cardCenter.x = rect.left + rect.width * 0.5
      field.cardCenter.y = rect.top + rect.height * 0.5
      field.cardHalfSize.x = rect.width * 0.5
      field.cardHalfSize.y = rect.height * 0.5
      material.uniforms.uCardCenter.value.set(field.cardCenter.x, field.cardCenter.y)
      material.uniforms.uCardHalfSize.value.set(field.cardHalfSize.x, field.cardHalfSize.y)
    }

    measureCard()
    snapElasticChain(field, STATIC_TIME)

    const handleResize = () => {
      const prevX = field.cardCenter.x
      const prevY = field.cardCenter.y
      field.width = Math.max(host.clientWidth, window.innerWidth || 1024)
      field.height = Math.max(host.clientHeight, window.innerHeight || 768)
      renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, field.width <= 640 ? 1.5 : 2))
      renderer.setSize(field.width, field.height, false)
      material.uniforms.uSize.value.set(field.width, field.height)
      measureCard()
      shiftElasticChain(field, field.cardCenter.x - prevX, field.cardCenter.y - prevY)
    }

    const resizeObserver = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(() => measureCard()) : null
    if (resizeObserver && cardRef.current) resizeObserver.observe(cardRef.current)

    pulseTriggerRef.current = () => spawnClickRipple(field, field.cardCenter.x, field.cardCenter.y, 0.65)

    const onPointerMove = (e: PointerEvent) => {
      if (e.pointerType === 'touch') return
      recordPointerMove(field, e.clientX, e.clientY, performance.now())
    }

    const onPointerDown = (e: PointerEvent) => {
      if (isInteractiveClickTarget(e.target)) return
      const cardEl = cardRef.current
      if (cardEl) {
        const rect = cardEl.getBoundingClientRect()
        if (e.clientX >= rect.left && e.clientX <= rect.right && e.clientY >= rect.top && e.clientY <= rect.bottom) {
          return
        }
      }
      spawnClickRipple(field, e.clientX, e.clientY, 1.0)
      if (e.pointerType !== 'touch') {
        recordPointerMove(field, e.clientX, e.clientY, performance.now())
        field.attention = Math.min(1, field.attention + 0.35)
      }
    }

    const onPointerLeave = () => {
      field.pointerIn = false
    }

    const onContextLost = (e: Event) => {
      e.preventDefault()
      setWebglUnavailable(true)
    }

    window.addEventListener('resize', handleResize, { passive: true })
    window.addEventListener('pointermove', onPointerMove, { passive: true })
    window.addEventListener('pointerdown', onPointerDown, { passive: true })
    document.addEventListener('pointerleave', onPointerLeave, { passive: true })
    window.addEventListener('blur', onPointerLeave)
    canvas.addEventListener('webglcontextlost', onContextLost)

    const reducedMotionQuery =
      typeof window.matchMedia === 'function' ? window.matchMedia('(prefers-reduced-motion: reduce)') : null
    let isCalm = Boolean(reducedMotionQuery?.matches)
    let rafId = 0
    let disposed = false
    let lastTs = 0

    const tick = (ts: number) => {
      rafId = 0
      if (disposed || document.hidden) {
        lastTs = 0
        return
      }
      const dt = lastTs ? Math.min(0.05, Math.max(0.001, (ts - lastTs) / 1000)) : 1 / 60
      lastTs = ts

      const { introEased, scale } = stepElasticField(field, dt, ts, isCalm)

      for (let i = 0; i < MAX_CLICK_RIPPLES; i += 1) {
        const rp = field.ripples[i]
        rippleUniforms[i].set(rp.x, rp.y, rp.age, rp.strength)
      }

      const target = targetColorsRef.current
      if (target) {
        const colorStep = 1 - Math.exp(-dt * 6.5)
        ;(material.uniforms.uColorA.value as Color).lerp(target.a, colorStep)
        ;(material.uniforms.uColorB.value as Color).lerp(target.b, colorStep)
        ;(material.uniforms.uColorC.value as Color).lerp(target.c, colorStep)
        ;(material.uniforms.uDustColor.value as Color).lerp(target.dust, colorStep)
        const desiredDark = target.isDark ? 1 : 0
        material.uniforms.uIsDark.value += (desiredDark - (material.uniforms.uIsDark.value as number)) * colorStep
        const desiredBlending = target.isDark ? AdditiveBlending : NormalBlending
        if (material.blending !== desiredBlending) {
          material.blending = desiredBlending
          material.needsUpdate = true
        }
      }

      material.uniforms.uTime.value = field.timeClock
      material.uniforms.uC0.value.set(field.c0.x, field.c0.y)
      material.uniforms.uC1.value.set(field.c1.x, field.c1.y)
      material.uniforms.uC2.value.set(field.c2.x, field.c2.y)
      material.uniforms.uScale.value = scale
      material.uniforms.uEnergy.value = field.energy
      material.uniforms.uIntro.value = introEased

      renderer.render(scene, camera)
      rafId = window.requestAnimationFrame(tick)
    }

    const startLoop = () => {
      if (disposed || rafId !== 0 || document.hidden) return
      lastTs = 0
      rafId = window.requestAnimationFrame(tick)
    }

    const onVisibilityChange = () => {
      if (document.hidden) {
        if (rafId !== 0) {
          window.cancelAnimationFrame(rafId)
          rafId = 0
          lastTs = 0
        }
      } else {
        startLoop()
      }
    }

    const onReducedMotionChange = (ev: MediaQueryListEvent) => {
      isCalm = ev.matches
      field.pointerIn = false
      if (isCalm) snapElasticChain(field, STATIC_TIME)
    }

    document.addEventListener('visibilitychange', onVisibilityChange)
    reducedMotionQuery?.addEventListener('change', onReducedMotionChange)
    startLoop()

    return () => {
      disposed = true
      pulseTriggerRef.current = null
      if (rafId !== 0) window.cancelAnimationFrame(rafId)
      window.removeEventListener('resize', handleResize)
      window.removeEventListener('pointermove', onPointerMove)
      window.removeEventListener('pointerdown', onPointerDown)
      document.removeEventListener('pointerleave', onPointerLeave)
      window.removeEventListener('blur', onPointerLeave)
      document.removeEventListener('visibilitychange', onVisibilityChange)
      reducedMotionQuery?.removeEventListener('change', onReducedMotionChange)
      canvas.removeEventListener('webglcontextlost', onContextLost)
      resizeObserver?.disconnect()
      geometry.dispose()
      material.dispose()
      renderer.dispose()
      if (canvas.parentElement === host) host.removeChild(canvas)
    }
  }, [cardRef])

  if (webglUnavailable) {
    return (
      <div
        aria-hidden="true"
        data-testid="auth-stage-fallback"
        className="pointer-events-none fixed inset-0 overflow-hidden app-auth-fallback-halo"
      />
    )
  }

  return (
    <div
      ref={hostRef}
      aria-hidden="true"
      data-testid="auth-particle-stage"
      className="pointer-events-none fixed inset-0 overflow-hidden"
    />
  )
}
