/**
 * Elastic Concentric Radial Field + Multi-Ripple Shockwave Shaders (Three.js GLSL3 Instanced Quads).
 * Combines a 3-point quadratic-Bezier trailing chain of concentric polar capsule rings with a
 * full-viewport precision dot matrix and up to 5 concurrent blank-space click shockwaves.
 */

export const MAX_CLICK_RIPPLES = 5
export const RIPPLE_LIFETIME_SEC = 2.0

export const AUTH_PARTICLE_VERTEX_SHADER = /* glsl */ `
  uniform vec2 uSize;
  uniform float uTime;
  uniform vec2 uC0;
  uniform vec2 uC1;
  uniform vec2 uC2;
  uniform float uScale;
  uniform float uEnergy;
  uniform float uIsDark;
  uniform float uIntro;
  uniform vec2 uCardCenter;
  uniform vec2 uCardHalfSize;
  uniform vec4 uRipples[${MAX_CLICK_RIPPLES}];
  uniform vec3 uColorA;
  uniform vec3 uColorB;
  uniform vec3 uColorC;
  uniform vec3 uDustColor;

  in vec4 aNode;

  out vec2 vLocal;
  out float vHalfLen;
  out float vRad;
  out vec3 vColor;
  out float vAlpha;
  out float vRippleGlow;

  vec2 quadBezier(vec2 a, vec2 b, vec2 c, float t) {
    float u = 1.0 - t;
    return u * u * a + 2.0 * u * t * b + t * t * c;
  }

  float sdRoundedBox(vec2 p, vec2 b, float r) {
    vec2 q = abs(p) - b + vec2(r);
    return min(max(q.x, q.y), 0.0) + length(max(q, 0.0)) - r;
  }

  vec3 themeSpectrum(float x) {
    float t = fract(x);
    vec3 c = mix(uColorA, uColorB, smoothstep(0.00, 0.34, t));
    c = mix(c, uColorC, smoothstep(0.34, 0.68, t));
    return mix(c, uColorA, smoothstep(0.68, 1.00, t));
  }

  // Computes cumulative displacement, luminous crest energy, and wave direction from active click ripples.
  void evaluateRipples(
    vec2 basePos,
    out vec2 totalShift,
    out float totalCrest,
    out vec2 waveDir
  ) {
    totalShift = vec2(0.0);
    totalCrest = 0.0;
    waveDir = vec2(1.0, 0.0);
    float maxRadius = max(uSize.x, uSize.y) * 0.68;
    float bestWeight = 0.0;

    for (int i = 0; i < ${MAX_CLICK_RIPPLES}; i++) {
      vec4 rp = uRipples[i];
      float strength = rp.w;
      float age = rp.z;
      if (strength <= 0.001 || age < 0.0 || age > ${RIPPLE_LIFETIME_SEC.toFixed(1)}) continue;

      float progress = clamp(age / 1.85, 0.0, 1.0);
      float ease = 1.0 - pow(1.0 - progress, 2.35);
      float waveR = ease * maxRadius;
      float fade = pow(1.0 - progress, 1.35) * strength;

      vec2 diff = basePos - rp.xy;
      float dist = length(diff);
      vec2 rDir = dist > 0.5 ? diff / dist : vec2(1.0, 0.0);

      float delta = dist - waveR;
      float waveWidth = mix(38.0, 86.0, progress);
      float env = exp(-(delta * delta) / (2.0 * waveWidth * waveWidth));
      // Primary expanding crest + subtle trailing water-like harmonic trough
      float waveForm = cos(delta * 0.055) * env;
      float crest = env * fade;

      totalShift += rDir * (waveForm * 26.0 * fade);
      totalCrest += crest;

      if (crest > bestWeight) {
        bestWeight = crest;
        waveDir = rDir;
      }
    }
    totalCrest = clamp(totalCrest, 0.0, 1.35);
  }

  void main() {
    float rawS = aNode.w;
    float seed = aNode.z;
    float isMob = step(uSize.x, 640.0);
    vec2 quad = position.xy;

    // ── Branch A: Full-viewport precision background dot matrix (reacts visibly to blank-space ripples) ──
    if (rawS < 0.0) {
      float ds = abs(rawS);
      vec2 basePos = aNode.xy * uSize + vec2(
        sin(uTime * 0.30 + seed * 6.28318),
        cos(uTime * 0.25 + seed * 4.71239)
      ) * 2.6;

      vec2 ripShift;
      float ripCrest;
      vec2 ripDir;
      evaluateRipples(basePos, ripShift, ripCrest, ripDir);

      vec2 pos = basePos + ripShift * 0.85;
      float cardClear = smoothstep(-6.0, 38.0, sdRoundedBox(pos - uCardCenter, uCardHalfSize, 16.0));

      // Dots stay tiny crisp specks at rest, and stretch into glowing mini-capsules when a click ripple sweeps through
      float baseRad = mix(0.82, 0.96, uIsDark) * ds;
      float rad = baseRad + ripCrest * 0.72;
      float halfLen = rad + ripCrest * 4.2;

      vec2 perp = vec2(-ripDir.y, ripDir.x);
      float pad = 1.2;
      vec2 local = vec2(quad.x * (halfLen + pad), quad.y * (rad + pad));
      vec2 px = pos + ripDir * local.x + perp * local.y;
      vec2 ndc = vec2((px.x / uSize.x) * 2.0 - 1.0, 1.0 - (px.y / uSize.y) * 2.0);
      gl_Position = vec4(ndc, 0.0, 1.0);

      float twinkle = 0.52 + 0.48 * sin(uTime * 0.85 + seed * 19.0);
      vec3 rippleTint = themeSpectrum(seed * 0.5 + uTime * 0.06);
      vColor = mix(uDustColor, rippleTint, clamp(ripCrest * 0.92, 0.0, 1.0));
      float restA = mix(0.24, 0.30, uIsDark) * twinkle;
      vAlpha = clamp(restA + ripCrest * 0.78, 0.0, 0.95) * cardClear * uIntro;
      vLocal = local;
      vHalfLen = halfLen;
      vRad = rad;
      vRippleGlow = ripCrest;
      return;
    }

    // ── Branch B: Elastic concentric polar capsule rings (3-point trailing Bezier chain) ──
    float ang0 = aNode.x;
    float rn0 = aNode.y;
    float t = uTime;

    float ang = ang0
      + 0.045 * sin(rn0 * 5.0 - t * 0.46 + seed * 3.1)
      + 0.024 * cos(ang0 * 2.0 + t * 0.31);

    float lobe = 1.0
      + 0.19 * sin(ang * 2.0 + t * 0.42 + 0.45)
      + 0.12 * cos(ang * 3.0 - t * 0.33 + 1.05)
      + 0.05 * sin(ang * 4.0 + t * 0.27);

    float breath = 1.0 + 0.045 * sin(t * 0.68) + uEnergy * 0.08;
    float squeezeY = mix(0.86, 0.90, uIsDark);
    float radWave = 1.0 + 0.055 * sin(rn0 * 7.6 - t * 1.45 + ang * 2.0);
    float rPx = rn0 * uScale * lobe * breath * radWave;

    float lagT = clamp(pow(rn0 / 1.25, 1.18), 0.0, 1.0);
    vec2 center = quadBezier(uC0, uC1, uC2, lagT);
    vec2 offset = vec2(cos(ang) * rPx, sin(ang) * rPx * squeezeY);
    offset += vec2(
      sin(t * 0.62 + seed * 6.28318 + rn0 * 4.0),
      cos(t * 0.54 + seed * 5.10 + ang * 3.0)
    ) * 3.0;

    vec2 basePos = center + offset;

    // Superimpose blank-space click shockwave ripples on the elastic rings
    vec2 ripShift;
    float ripCrest;
    vec2 ripDir;
    evaluateRipples(basePos, ripShift, ripCrest, ripDir);

    vec2 pos = basePos + ripShift;

    vec2 rVec = pos - mix(uC0, center, 0.35);
    float rLen = length(rVec);
    vec2 baseDir = rLen > 0.001 ? rVec / rLen : vec2(1.0, 0.0);
    vec2 dir = normalize(mix(baseDir, ripDir, clamp(ripCrest * 0.42, 0.0, 0.55)));
    vec2 perp = vec2(-dir.y, dir.x);

    float crestCenter = 0.86 + 0.08 * sin(ang * 2.0 - t * 0.38);
    float rel = rn0 - crestCenter;
    float sigma = mix(0.36, 0.22, step(0.0, rel));
    float shell = exp(-(rel * rel) / (2.0 * sigma * sigma));
    float hollow = smoothstep(0.24, 0.72, rn0);
    float outerFade = 1.0 - smoothstep(1.04, 1.32, rn0);
    float pulse = 0.86 + 0.14 * sin(rn0 * 9.5 - t * 1.9 + seed * 3.5);
    float act = clamp(shell * hollow * outerFade * pulse + ripCrest * 0.52, 0.0, 1.15);

    float dotR = mix(0.56, 0.68, uIsDark) * rawS;
    float peakR = mix(mix(1.26, 1.02, isMob), mix(1.44, 1.14, isMob), uIsDark) * rawS;
    float peakHL = mix(mix(4.25, 3.05, isMob), mix(4.95, 3.55, isMob), uIsDark)
      * (0.68 + 0.56 * fract(seed * 6.13));

    float ramp = smoothstep(0.06, 0.92, act);
    float rad = mix(dotR, peakR, ramp) + ripCrest * 0.42;
    float halfLen = mix(dotR, max(dotR, peakHL), pow(ramp, 1.15) * smoothstep(0.28, 0.95, rn0))
      + ripCrest * 2.4;

    vec2 normOff = offset / max(uScale * 1.25, 1.0);
    float colorPhase = (ang / 6.2831853) + normOff.x * 0.16 - normOff.y * 0.14 + t * 0.022 + 0.04;
    vec3 col = themeSpectrum(colorPhase);
    vColor = mix(col, mix(uColorC, vec3(1.0), 0.28), clamp(ripCrest * 0.45, 0.0, 0.55));

    float cardClear = smoothstep(-8.0, 42.0, sdRoundedBox(pos - uCardCenter, uCardHalfSize, 16.0));
    float innerA = smoothstep(0.14, 0.52, rn0) * mix(0.20, 0.24, uIsDark);
    float peakA = mix(mix(0.92, 0.76, isMob), mix(0.94, 0.80, isMob), uIsDark)
      * (0.74 + 0.26 * fract(seed * 9.7));
    float bloom = max(step(1.0, uIntro), smoothstep(0.0, 0.42, uIntro - rn0 * 0.44));
    vAlpha = clamp(mix(innerA, peakA, smoothstep(0.04, 0.82, act)) + ripCrest * 0.30, 0.0, 0.98)
      * outerFade * bloom * cardClear;

    float pad = 1.25;
    vec2 local = vec2(quad.x * (halfLen + pad), quad.y * (rad + pad));
    vec2 px = pos + dir * local.x + perp * local.y;
    vec2 ndc = vec2((px.x / uSize.x) * 2.0 - 1.0, 1.0 - (px.y / uSize.y) * 2.0);
    gl_Position = vec4(ndc, 0.0, 1.0);

    vLocal = local;
    vHalfLen = halfLen;
    vRad = rad;
    vRippleGlow = ripCrest;
  }
`

export const AUTH_PARTICLE_FRAGMENT_SHADER = /* glsl */ `
  in vec2 vLocal;
  in float vHalfLen;
  in float vRad;
  in vec3 vColor;
  in float vAlpha;
  in float vRippleGlow;

  out vec4 fragColor;

  void main() {
    if (vAlpha < 0.005) discard;
    float body = max(vHalfLen - vRad, 0.0);
    vec2 q = vec2(max(abs(vLocal.x) - body, 0.0), vLocal.y);
    float d = length(q) - vRad;
    float aa = max(fwidth(d), 0.65);
    float a = vAlpha * (1.0 - smoothstep(-aa * 0.35, aa * 0.85, d));
    if (a < 0.005) discard;
    vec3 linearCol = mix(vColor, min(vColor * 1.22 + vec3(0.06), vec3(1.0)), clamp(vRippleGlow * 0.55, 0.0, 0.6));
    vec3 finalCol = pow(max(linearCol, vec3(0.0)), vec3(1.0 / 2.2));
    fragColor = vec4(finalCol, a);
  }
`

const TAU = Math.PI * 2

function mulberry32(seed: number): () => number {
  let a = seed >>> 0
  return () => {
    a = (a + 0x6d2b79f5) >>> 0
    let t = Math.imul(a ^ (a >>> 15), 1 | a)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

export function buildElasticFieldGeometry(isMobile: boolean): { nodes: Float32Array; count: number } {
  const rings = isMobile ? 18 : 28
  const refStep = isMobile ? 0.105 : 0.072
  const rand = mulberry32(20261231)
  const items: number[] = []

  // 1. Elastic concentric polar rings with golden-ratio angular stagger
  for (let i = 0; i < rings; i += 1) {
    const f = i / Math.max(1, rings - 1)
    const rBase = 0.14 + Math.pow(f, 1.08) * 1.18
    const dr = 1.18 / rings
    const ringCount = Math.max(12, Math.round((TAU * rBase) / (refStep * (0.9 + 0.2 * f))))
    const ringOffset = i * 0.381966 * TAU
    for (let j = 0; j < ringCount; j += 1) {
      const ang = ringOffset + (j / ringCount) * TAU + (rand() * 2 - 1) * (TAU / ringCount) * 0.26
      const rn = rBase + (rand() * 2 - 1) * dr * 0.28
      const seed = rand()
      const sz = 0.72 + rand() * 0.56
      items.push(ang, rn, seed, sz)
    }
  }

  // 2. Full-viewport jittered precision dot matrix (negative size flags background layer)
  const cols = isMobile ? 28 : 46
  const rows = isMobile ? 20 : 28
  for (let r = 0; r < rows; r += 1) {
    const stagger = r % 2 === 1 ? 0.5 : 0
    for (let c = 0; c < cols; c += 1) {
      const u = (c + stagger + 0.5 + (rand() - 0.5) * 0.78) / cols
      const v = (r + 0.5 + (rand() - 0.5) * 0.78) / rows
      const seed = rand()
      const sz = -(0.55 + rand() * 0.4)
      items.push(u, v, seed, sz)
    }
  }

  return { nodes: new Float32Array(items), count: items.length / 4 }
}
