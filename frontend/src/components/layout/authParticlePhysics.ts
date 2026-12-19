/**
 * Pure critically-damped elastic 3-point trailing chain & click-ripple physics
 * for the MergeRail login particle field (zero Three.js or DOM dependencies).
 */

import { MAX_CLICK_RIPPLES, RIPPLE_LIFETIME_SEC } from './authParticleShaders'

export const STATIC_TIME = 1.42
const CALM_RATE = 0.35
const WANDER_RATE = 0.55
const SPRING = 5.0
const TRAIL_MID_S = 0.36
const TRAIL_OUT_S = 0.52
const STRETCH = 0.22
const REACH = 0.74
const HOVER = 0.2
const NOTICE_PX = 140
const HOLD_S = 2.4
const LET_GO_S = 3.6
const LEAVE_S = 0.9
const FOLLOW_IN_S = 0.22
const FOLLOW_OUT_S = 0.95
const INTRO_S = 1.4

interface Vec2 {
  x: number
  y: number
}

interface RippleSlot {
  x: number
  y: number
  age: number
  strength: number
}

export interface ElasticFieldState {
  width: number
  height: number
  cardCenter: Vec2
  cardHalfSize: Vec2
  c0: Vec2
  c1: Vec2
  c2: Vec2
  v0: Vec2
  pointer: Vec2
  pointerIn: boolean
  attention: number
  follow: number
  energy: number
  intro: number
  timeClock: number
  pathClock: number
  lastMoveTs: number
  ripples: RippleSlot[]
  nextRippleIdx: number
}

function clamp(v: number, lo: number, hi: number): number {
  return v < lo ? lo : v > hi ? hi : v
}

export function computeFieldScale(state: ElasticFieldState): number {
  const cardFloor = Math.max(state.cardHalfSize.x, state.cardHalfSize.y) * 1.48
  return clamp(Math.max(state.width * 0.34, state.height * 0.48, cardFloor), 240, 520)
}

function wanderPosition(state: ElasticFieldState, pathT: number): [number, number] {
  const ampX = state.width * (state.width <= 640 ? 0.14 : 0.12)
  const ampY = state.height * 0.08
  return [
    state.cardCenter.x +
      Math.sin(pathT * 0.31 + 0.35) * ampX * 0.74 +
      Math.cos(pathT * 0.18 - 0.5) * ampX * 0.26,
    state.cardCenter.y +
      Math.cos(pathT * 0.26 + 0.4) * ampY * 0.72 +
      Math.sin(pathT * 0.41) * ampY * 0.28,
  ]
}

export function createElasticFieldState(width: number, height: number): ElasticFieldState {
  const cx = width * 0.5
  const cy = height * 0.5
  const state: ElasticFieldState = {
    width,
    height,
    cardCenter: { x: cx, y: cy },
    cardHalfSize: { x: 224, y: 176 },
    c0: { x: cx, y: cy },
    c1: { x: cx, y: cy },
    c2: { x: cx, y: cy },
    v0: { x: 0, y: 0 },
    pointer: { x: cx, y: cy },
    pointerIn: false,
    attention: 0,
    follow: 0,
    energy: 0,
    intro: 0,
    timeClock: STATIC_TIME,
    pathClock: STATIC_TIME,
    lastMoveTs: -1e9,
    ripples: Array.from({ length: MAX_CLICK_RIPPLES }, () => ({ x: 0, y: 0, age: 99, strength: 0 })),
    nextRippleIdx: 0,
  }
  snapElasticChain(state, STATIC_TIME)
  return state
}

export function snapElasticChain(state: ElasticFieldState, pathT: number): void {
  const [x0, y0] = wanderPosition(state, pathT)
  const [x1, y1] = wanderPosition(state, pathT - 0.52)
  const [x2, y2] = wanderPosition(state, pathT - 1.12)
  state.c0.x = x0
  state.c0.y = y0
  state.c1.x = x1
  state.c1.y = y1
  state.c2.x = x2
  state.c2.y = y2
  state.v0.x = 0
  state.v0.y = 0
}

export function shiftElasticChain(state: ElasticFieldState, dx: number, dy: number): void {
  state.c0.x += dx
  state.c0.y += dy
  state.c1.x += dx
  state.c1.y += dy
  state.c2.x += dx
  state.c2.y += dy
}

export function spawnClickRipple(state: ElasticFieldState, x: number, y: number, strength: number): void {
  const slot = state.ripples[state.nextRippleIdx]
  slot.x = x
  slot.y = y
  slot.age = 0
  slot.strength = strength
  state.nextRippleIdx = (state.nextRippleIdx + 1) % MAX_CLICK_RIPPLES
}

export function recordPointerMove(state: ElasticFieldState, x: number, y: number, nowTs: number): void {
  const travel = state.pointerIn ? Math.hypot(x - state.pointer.x, y - state.pointer.y) : 0
  state.pointer.x = x
  state.pointer.y = y
  state.pointerIn = true
  state.attention = Math.min(1, state.attention + travel / NOTICE_PX)
  state.lastMoveTs = nowTs
}

function trailPoint(c: Vec2, lead: Vec2, seconds: number, slack: number, dt: number): void {
  const dx = lead.x - c.x
  const dy = lead.y - c.y
  const e = Math.exp(-dt / seconds)
  const keep = e / Math.sqrt(1 + ((dx * dx + dy * dy) / (slack * slack)) * (1 - e * e))
  c.x = lead.x - dx * keep
  c.y = lead.y - dy * keep
}

export function stepElasticField(
  state: ElasticFieldState,
  dt: number,
  nowTs: number,
  isCalm: boolean,
): { introEased: number; scale: number } {
  if (isCalm) {
    state.timeClock += dt * CALM_RATE
    snapElasticChain(state, STATIC_TIME)
    state.energy += (0 - state.energy) * (1 - Math.exp(-4.0 * dt))
    state.attention = 0
    state.follow = 0
  } else {
    state.timeClock += dt
    state.pathClock += dt * WANDER_RATE

    if (!state.pointerIn) {
      state.attention *= Math.exp(-dt / LEAVE_S)
    } else if (nowTs - state.lastMoveTs > HOLD_S * 1000) {
      state.attention *= Math.exp(-dt / LET_GO_S)
    }

    const want = state.pointerIn ? state.attention : 0
    state.follow +=
      (want - state.follow) * (1 - Math.exp(-dt / (want > state.follow ? FOLLOW_IN_S : FOLLOW_OUT_S)))

    const [wx, wy] = wanderPosition(state, state.pathClock)
    let tx = wx
    let ty = wy
    if (state.follow > 0.0005) {
      const nearX =
        state.cardCenter.x + (state.pointer.x - state.cardCenter.x) * REACH + (wx - state.cardCenter.x) * HOVER
      const nearY =
        state.cardCenter.y + (state.pointer.y - state.cardCenter.y) * REACH + (wy - state.cardCenter.y) * HOVER
      tx += (nearX - tx) * state.follow
      ty += (nearY - ty) * state.follow
    }

    const decay = Math.exp(-SPRING * dt)
    const offX = state.c0.x - tx
    const pushX = (state.v0.x + SPRING * offX) * dt
    state.c0.x = tx + (offX + pushX) * decay
    state.v0.x = (state.v0.x - SPRING * pushX) * decay

    const offY = state.c0.y - ty
    const pushY = (state.v0.y + SPRING * offY) * dt
    state.c0.y = ty + (offY + pushY) * decay
    state.v0.y = (state.v0.y - SPRING * pushY) * decay

    const slack = computeFieldScale(state) * STRETCH
    trailPoint(state.c1, state.c0, TRAIL_MID_S, slack, dt)
    trailPoint(state.c2, state.c1, TRAIL_OUT_S, slack, dt)

    const speedNorm = Math.hypot(state.v0.x, state.v0.y) / 480
    state.energy += (Math.min(0.95, speedNorm) - state.energy) * (1 - Math.exp(-3.0 * dt))
  }

  if (state.intro < 1) state.intro = Math.min(1, state.intro + dt / INTRO_S)
  const invIntro = 1 - state.intro
  const introEased = 1 - invIntro * invIntro * invIntro

  for (let i = 0; i < MAX_CLICK_RIPPLES; i += 1) {
    const rp = state.ripples[i]
    if (rp.strength > 0) {
      rp.age += dt
      if (rp.age > RIPPLE_LIFETIME_SEC) rp.strength = 0
    }
  }

  const scale = computeFieldScale(state) * (isCalm ? 1 : 0.94 + 0.06 * introEased)
  return { introEased, scale }
}
