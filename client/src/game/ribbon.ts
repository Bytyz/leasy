import {
  Buffer,
  BufferUsage,
  Container,
  Geometry,
  Mesh,
  MeshGeometry,
  Shader,
  Sprite,
  Texture,
  UniformGroup,
} from 'pixi.js';
import type { Point } from '../net/protocol';
import type { SkinDef } from './config';

// One dynamic ribbon per snake. The server and prediction give us a
// centerline (head -> tail); this class turns it into a triangle strip with
// round caps and paints it in two passes sharing one geometry buffer:
//   1) under pass: kill highlight, boost glow, dark outline, bright rim
//   2) body pass: opaque body + inner highlight stripe, clipped to the radius
// The opaque body drawn after the full under-layered silhouette is what makes
// self-overlapping loops/tight bends seamless: interior outline folds are
// covered, and overlapping body triangles write identical colour. No vector
// Graphics are rebuilt per frame; only the used prefix of the two vertex
// buffers is re-uploaded.

const MAX_POINTS = 512;
const SMOOTH_SUBDIVISIONS = 4;
const CAP_SEGMENTS = 14;
const CAP_VERTS = CAP_SEGMENTS + 2; // center + arc points
const CAPS_VERTS = CAP_VERTS * 2;
const BODY_BASE = CAPS_VERTS;
const TOTAL_VERTS = BODY_BASE + MAX_POINTS * 2;
const CAP_INDICES = CAP_SEGMENTS * 3 * 2;
const TOTAL_INDICES = CAP_INDICES + (MAX_POINTS - 1) * 6;

// Geometry must extend past the last painted layer by at least the screen
// space anti-alias margin, otherwise the outline/glow would be cut by the
// mesh edge at very low zoom.
// Forward offset of the eye pair from the head centre, as a fraction of body
// radius. Also used as the magnet target for eaten food.
export const EYE_FORWARD_FACTOR = 0.32;

const PAD_BASE = 4.5;
const PAD_BOOST = 11;
const PAD_HIGHLIGHT = 13;

// Skin layer B: overlapping shaded scale/bead quads along the same spine,
// rendered in one mesh per snake (one draw call, no per-bead display objects).
const MAX_BEADS = 512;
const BEAD_RADIUS_FACTOR = 0.72;
// Consecutive scales overlap with a 40%-of-radius spacing step: each segment
// centre sits 0.4 * r from the previous one, so segments layer densely along
// the body.
const BEAD_STEP_FACTOR = 0.4;

const VERTEX_SRC = `#version 300 es
in vec2 aPosition;
in vec2 aUV;
out vec2 vUV;

uniform mat3 uProjectionMatrix;
uniform mat3 uWorldTransformMatrix;
uniform mat3 uTransformMatrix;

void main() {
  mat3 mvp = uProjectionMatrix * uWorldTransformMatrix * uTransformMatrix;
  vec3 pos = mvp * vec3(aPosition, 1.0);
  gl_Position = vec4(pos.xy, 0.0, 1.0);
  vUV = aUV;
}`;

const FRAGMENT_SRC = `#version 300 es
precision highp float;

in vec2 vUV;
out vec4 finalColor;

uniform vec4 uColor;
uniform vec4 uWorldColorAlpha;
uniform vec4 uSnakeColor;
uniform vec4 uSnakeColor2;
uniform vec2 uStripe;
uniform float uRadius;
uniform float uHalfWidth;
uniform float uBoost;
uniform float uHighlight;
uniform float uMode;

float diskMask(float d, float edge, float aa) {
  return 1.0 - smoothstep(edge - aa, edge + aa, d);
}

void over(inout vec4 dst, vec3 rgb, float alpha) {
  alpha = clamp(alpha, 0.0, 1.0);
  dst.rgb = rgb * alpha + dst.rgb * (1.0 - alpha);
  dst.a = alpha + dst.a * (1.0 - alpha);
}

vec3 snakeBaseColor(float u) {
  if (uStripe.x <= 0.0001) return uSnakeColor.rgb;
  float cycle = u / (2.0 * uStripe.x) + uStripe.y;
  float aa = clamp(fwidth(cycle) * 0.75, 0.0005, 0.45);
  float c = fract(cycle);
  float band = smoothstep(0.5 - aa, 0.5 + aa, c);
  return mix(uSnakeColor.rgb, uSnakeColor2.rgb, band);
}

void main() {
  float r = uRadius;
  float d = abs(vUV.y) * uHalfWidth;
  float aa = max(fwidth(d), 0.0005);
  vec3 body = snakeBaseColor(vUV.x);
  vec3 dark = vec3(5.0 / 255.0, 8.0 / 255.0, 16.0 / 255.0);
  vec3 white = vec3(1.0);

  if (uMode > 0.5) {
    float inside = diskMask(d, r, aa);
    if (inside <= 0.001) discard;
    float stripe = diskMask(d, max(1.0, r * 0.275), aa);
    vec3 c = mix(body, white, stripe * 0.12);
    finalColor = vec4(c * inside, inside) * uColor * uWorldColorAlpha;
    return;
  }

  vec4 col = vec4(0.0);
  if (uHighlight > 0.001) {
    float h = clamp(uHighlight, 0.0, 1.0);
    over(col, vec3(1.0, 95.0 / 255.0, 124.0 / 255.0), diskMask(d, r + 11.0, aa) * 0.45 * h);
    over(col, white, diskMask(d, r + 5.0, aa) * 0.65 * h);
  }
  if (uBoost > 0.001) {
    float b = clamp(uBoost, 0.0, 1.0);
    over(col, white, diskMask(d, r + 9.0, aa) * 0.09 * b);
    over(col, body, diskMask(d, r + 4.0, aa) * 0.22 * b);
  }
  over(col, dark, diskMask(d, r + 2.5, aa) * 0.9);
  over(col, white, diskMask(d, r + 1.0, aa) * 0.22);

  finalColor = col * uColor * uWorldColorAlpha;
}`;

const BEAD_VERTEX_SRC = `#version 300 es
in vec2 aPosition;
in vec2 aUV;
in vec2 aData;
out vec2 vUV;
out vec2 vData;

uniform mat3 uProjectionMatrix;
uniform mat3 uWorldTransformMatrix;
uniform mat3 uTransformMatrix;

void main() {
  mat3 mvp = uProjectionMatrix * uWorldTransformMatrix * uTransformMatrix;
  vec3 pos = mvp * vec3(aPosition, 1.0);
  gl_Position = vec4(pos.xy, 0.0, 1.0);
  vUV = aUV;
  vData = aData;
}`;

const BEAD_FRAGMENT_SRC = `#version 300 es
precision highp float;

in vec2 vUV;
in vec2 vData;
out vec4 finalColor;

uniform vec4 uColor;
uniform vec4 uWorldColorAlpha;
uniform vec4 uSnakeColor;
uniform vec4 uSnakeColor2;
uniform vec2 uStripe;
uniform vec2 uBeadState;

void main() {
  float rr = dot(vUV, vUV);
  float r = sqrt(rr);
  float aa = max(fwidth(r), 0.0005) * 1.15;
  float mask = 1.0 - smoothstep(1.0 - aa, 1.0, r);
  if (mask <= 0.001) discard;

  vec3 base = uSnakeColor.rgb;
  if (uStripe.x > 0.0001) {
    float c = fract(vData.y / (2.0 * uStripe.x) + uStripe.y);
    base = c < 0.5 ? uSnakeColor.rgb : uSnakeColor2.rgb;
  }
  float tone = vData.x;
  vec3 beadTone = mix(base * 0.86, min(base * 1.12 + 0.05, vec3(1.0)), tone);

  // Round bead shading with a fixed top-left key light.
  float nz = sqrt(max(0.0, 1.0 - rr));
  vec3 n = vec3(vUV, nz);
  vec3 lightDir = normalize(vec3(-0.42, -0.55, 0.72));
  float ndl = max(dot(n, lightDir), 0.0);
  vec3 col = beadTone * (0.76 + 0.46 * ndl);

  // Soft dark lip around the lower/outer edge separates overlapping scales.
  float lip = smoothstep(0.58, 0.96, r);
  col = mix(col, base * 0.46, lip * 0.46);

  // Specular pin + soft sheen make the bead read as a rounded glossy scale.
  vec3 halfVec = normalize(lightDir + vec3(0.0, 0.0, 1.0));
  float spec = pow(max(dot(n, halfVec), 0.0), 28.0);
  col += vec3(1.0) * spec * 0.58;
  float sheen = smoothstep(0.62, 0.0, length(vUV - vec2(-0.27, -0.36)));
  col += vec3(1.0) * sheen * 0.10;

  // Boost / killer highlight slightly lifts the scales with the body.
  col += base * uBeadState.x * 0.10 + vec3(1.0) * uBeadState.y * 0.06;

  float alpha = mask * 0.94;
  finalColor = vec4(col * alpha, alpha) * uColor * uWorldColorAlpha;
}`;

/** Small white eye with a forward pupil; tinted/rotated by SnakeRibbon. */
export function createEyeTexture(): Texture {
  const size = 64;
  const canvas = document.createElement('canvas');
  canvas.width = size;
  canvas.height = size;
  const ctx = canvas.getContext('2d');
  if (ctx) {
    ctx.clearRect(0, 0, size, size);
    ctx.fillStyle = '#ffffff';
    ctx.beginPath();
    ctx.arc(32, 32, 30, 0, Math.PI * 2);
    ctx.fill();
    ctx.fillStyle = '#080b12';
    ctx.beginPath();
    ctx.arc(39.5, 32, 14, 0, Math.PI * 2);
    ctx.fill();
  }
  return Texture.from(canvas);
}

export class SnakeRibbon extends Container {
  private readonly geometry: MeshGeometry;
  private readonly underShader: Shader;
  private readonly bodyShader: Shader;
  private readonly beadShader: Shader;
  private readonly underParams: UniformGroup;
  private readonly bodyParams: UniformGroup;
  private readonly beadParams: UniformGroup;
  private readonly beadGeometry: Geometry;
  private readonly color = new Float32Array([1, 1, 1, 1]);
  private readonly color2 = new Float32Array([1, 1, 1, 1]);
  private readonly stripe = new Float32Array([0, 0]);
  private readonly beadState = new Float32Array([0, 0]);
  private readonly eyeL: Sprite;
  private readonly eyeR: Sprite;
  private disposed = false;
  private lastColorHex = -1;
  private lastAccentHex = -1;
  private lastBand = -1;

  // Scratch buffers reused every frame.
  private readonly sx = new Float32Array(MAX_POINTS);
  private readonly sy = new Float32Array(MAX_POINTS);
  private readonly segLen = new Float32Array(MAX_POINTS);
  private readonly segDX = new Float32Array(MAX_POINTS);
  private readonly segDY = new Float32Array(MAX_POINTS);
  private readonly arc = new Float32Array(MAX_POINTS);

  private readonly positions = new Float32Array(TOTAL_VERTS * 2);
  private readonly uvs = new Float32Array(TOTAL_VERTS * 2);
  private readonly beadPositions = new Float32Array(MAX_BEADS * 4 * 2);
  private readonly beadUvs = new Float32Array(MAX_BEADS * 4 * 2);
  private readonly beadData = new Float32Array(MAX_BEADS * 4 * 2);
  private totalArc = 0;

  constructor(eyeTexture: Texture) {
    super();
    const indices = new Uint32Array(TOTAL_INDICES);
    let ii = 0;
    for (let cap = 0; cap < 2; cap++) {
      const base = cap * CAP_VERTS;
      for (let k = 0; k < CAP_SEGMENTS; k++) {
        indices[ii++] = base;
        indices[ii++] = base + 1 + k;
        indices[ii++] = base + 2 + k;
      }
    }
    for (let i = 0; i < MAX_POINTS - 1; i++) {
      const l = BODY_BASE + 2 * i;
      const r = l + 1;
      const nl = l + 2;
      const nr = l + 3;
      indices[ii++] = l;
      indices[ii++] = r;
      indices[ii++] = nl;
      indices[ii++] = r;
      indices[ii++] = nr;
      indices[ii++] = nl;
    }

    this.geometry = new MeshGeometry({
      positions: this.positions,
      uvs: this.uvs,
      indices,
    });
    this.geometry.indexCount = CAP_INDICES;

    const makeParams = (mode: number): UniformGroup =>
      new UniformGroup({
        uSnakeColor: { value: this.color, type: 'vec4<f32>' },
        uSnakeColor2: { value: this.color2, type: 'vec4<f32>' },
        uStripe: { value: this.stripe, type: 'vec2<f32>' },
        uRadius: { value: 10, type: 'f32' },
        uHalfWidth: { value: 14, type: 'f32' },
        uBoost: { value: 0, type: 'f32' },
        uHighlight: { value: 0, type: 'f32' },
        uMode: { value: mode, type: 'f32' },
      });
    this.underParams = makeParams(0);
    this.bodyParams = makeParams(1);
    this.underShader = Shader.from({
      gl: { vertex: VERTEX_SRC, fragment: FRAGMENT_SRC },
      resources: { params: this.underParams },
    });
    this.bodyShader = Shader.from({
      gl: { vertex: VERTEX_SRC, fragment: FRAGMENT_SRC },
      resources: { params: this.bodyParams },
    });

    const underMesh = new Mesh({ geometry: this.geometry, shader: this.underShader });
    const bodyMesh = new Mesh({ geometry: this.geometry, shader: this.bodyShader });

    const beadIndices = new Uint32Array(MAX_BEADS * 6);
    for (let q = 0; q < MAX_BEADS; q++) {
      const b = q * 4;
      const o = q * 6;
      beadIndices[o] = b;
      beadIndices[o + 1] = b + 1;
      beadIndices[o + 2] = b + 2;
      beadIndices[o + 3] = b;
      beadIndices[o + 4] = b + 2;
      beadIndices[o + 5] = b + 3;
    }
    const beadPosBuffer = new Buffer({
      data: this.beadPositions,
      usage: BufferUsage.VERTEX | BufferUsage.COPY_DST,
      shrinkToFit: false,
      label: 'bead-positions',
    });
    const beadUvBuffer = new Buffer({
      data: this.beadUvs,
      usage: BufferUsage.VERTEX | BufferUsage.COPY_DST,
      shrinkToFit: false,
      label: 'bead-uvs',
    });
    const beadDataBuffer = new Buffer({
      data: this.beadData,
      usage: BufferUsage.VERTEX | BufferUsage.COPY_DST,
      shrinkToFit: false,
      label: 'bead-data',
    });
    const beadIndexBuffer = new Buffer({
      data: beadIndices,
      usage: BufferUsage.INDEX | BufferUsage.COPY_DST,
      shrinkToFit: false,
      label: 'bead-indices',
    });
    this.beadGeometry = new Geometry({
      attributes: {
        aPosition: { buffer: beadPosBuffer, format: 'float32x2', stride: 8, offset: 0 },
        aUV: { buffer: beadUvBuffer, format: 'float32x2', stride: 8, offset: 0 },
        aData: { buffer: beadDataBuffer, format: 'float32x2', stride: 8, offset: 0 },
      },
      indexBuffer: beadIndexBuffer,
    });
    this.beadGeometry.indexCount = 0;
    this.beadParams = new UniformGroup({
      uSnakeColor: { value: this.color, type: 'vec4<f32>' },
      uSnakeColor2: { value: this.color2, type: 'vec4<f32>' },
      uStripe: { value: this.stripe, type: 'vec2<f32>' },
      uBeadState: { value: this.beadState, type: 'vec2<f32>' },
    });
    this.beadShader = Shader.from({
      gl: { vertex: BEAD_VERTEX_SRC, fragment: BEAD_FRAGMENT_SRC },
      resources: { params: this.beadParams },
    });
    const beadMesh = new Mesh({ geometry: this.beadGeometry, shader: this.beadShader });

    this.eyeL = new Sprite(eyeTexture);
    this.eyeR = new Sprite(eyeTexture);
    this.eyeL.anchor.set(0.5);
    this.eyeR.anchor.set(0.5);
    this.addChild(underMesh, bodyMesh, beadMesh, this.eyeL, this.eyeR);
    this.visible = false;
  }

  /** Draw the snake body from a head -> tail centerline. */
  render(
    path: Point[],
    radius: number,
    skin: SkinDef,
    boost: boolean,
    highlighted: boolean,
    angle: number,
  ): void {
    if (this.disposed) return;
    const L = path.length;
    if (L === 0) {
      this.visible = false;
      return;
    }
    const r = Math.max(radius, 2.5);
    const W = r + (highlighted ? PAD_HIGHLIGHT : boost ? PAD_BOOST : PAD_BASE);
    const accent = skin.accent ?? skin.color;
    const band = skin.accent !== undefined ? (skin.bandWidth ?? 2.4) : 0;
    if (skin.color !== this.lastColorHex || accent !== this.lastAccentHex || band !== this.lastBand) {
      this.lastColorHex = skin.color;
      this.lastAccentHex = accent;
      this.lastBand = band;
      this.color[0] = ((skin.color >> 16) & 0xff) / 255;
      this.color[1] = ((skin.color >> 8) & 0xff) / 255;
      this.color[2] = (skin.color & 0xff) / 255;
      this.color[3] = 1;
      this.color2[0] = ((accent >> 16) & 0xff) / 255;
      this.color2[1] = ((accent >> 8) & 0xff) / 255;
      this.color2[2] = (accent & 0xff) / 255;
      this.color2[3] = 1;
      this.stripe[0] = band;
      this.stripe[1] = 0;
    }

    const n = this.buildSpine(path);
    this.writeBody(n, r, W);
    this.writeCaps(n, angle, r, W);

    const usedVerts = BODY_BASE + 2 * n;
    this.geometry.indexCount = CAP_INDICES + Math.max(0, n - 1) * 6;
    const bytes = usedVerts * 2 * 4;
    this.geometry.getBuffer('aPosition').update(bytes);
    this.geometry.getBuffer('aUV').update(bytes);

    const beadCount = this.writeBeads(n, r);
    this.beadGeometry.indexCount = beadCount * 6;
    const beadBytes = beadCount * 4 * 2 * 4;
    this.beadGeometry.getBuffer('aPosition').update(beadBytes);
    this.beadGeometry.getBuffer('aUV').update(beadBytes);
    this.beadGeometry.getBuffer('aData').update(beadBytes);
    this.beadState[0] = boost ? 1 : 0;
    this.beadState[1] = highlighted ? 1 : 0;

    const under = this.underParams.uniforms;
    under.uRadius = r;
    under.uHalfWidth = W;
    under.uBoost = boost ? 1 : 0;
    under.uHighlight = highlighted ? 1 : 0;
    const body = this.bodyParams.uniforms;
    body.uRadius = r;
    body.uHalfWidth = W;

    // Eyes: white+pupil sprite rotated along the heading.
    const headX = path[0].x;
    const headY = path[0].y;
    const dirX = Math.cos(angle);
    const dirY = Math.sin(angle);
    const perpX = -dirY;
    const perpY = dirX;
    const forward = r * EYE_FORWARD_FACTOR;
    const side = r * 0.42;
    const eyeSize = Math.max(1.8, r * 0.3) * (64 / 30);
    const cx = headX + dirX * forward;
    const cy = headY + dirY * forward;
    this.eyeL.position.set(cx - perpX * side, cy - perpY * side);
    this.eyeR.position.set(cx + perpX * side, cy + perpY * side);
    this.eyeL.rotation = angle;
    this.eyeR.rotation = angle;
    this.eyeL.width = this.eyeL.height = eyeSize;
    this.eyeR.width = this.eyeR.height = eyeSize;
    this.visible = true;
  }

  hide(): void {
    this.visible = false;
  }

  dispose(): void {
    if (this.disposed) return;
    this.disposed = true;
    this.destroy({ children: true });
    this.geometry.destroy();
    this.beadGeometry.destroy();
    this.underShader.destroy(false);
    this.bodyShader.destroy(false);
    this.beadShader.destroy(false);
  }

  // Catmull-Rom resample of the input polyline into up to MAX_POINTS samples.
  // Input arrays from remote interpolation are already arc-length ordered;
  // smoothing removes visible polygonal corners from coarse LOD outlines.
  private buildSpine(path: Point[]): number {
    const L = path.length;
    const sx = this.sx;
    const sy = this.sy;
    if (L === 1) {
      sx[0] = path[0].x;
      sy[0] = path[0].y;
      return 1;
    }
    const k = Math.max(1, Math.min(SMOOTH_SUBDIVISIONS, Math.floor((MAX_POINTS - 1) / (L - 1))));
    let n = 0;
    for (let i = 0; i < L - 1; i++) {
      const p0 = path[i > 0 ? i - 1 : 0];
      const p1 = path[i];
      const p2 = path[i + 1];
      const p3 = path[i + 2 < L ? i + 2 : L - 1];
      // Chord-length-scaled Hermite tangents (same shape as uniform
      // Catmull-Rom when points are evenly spaced). The final tail point can
      // sit arbitrarily close to the previous spine grid point; uniform
      // tangents there overshoot into a loop and flip the tail cap, so scale
      // each tangent by the local chord ratio to keep the curve bounded.
      const d0 = Math.hypot(p1.x - p0.x, p1.y - p0.y);
      const d1 = Math.hypot(p2.x - p1.x, p2.y - p1.y);
      const d2 = Math.hypot(p3.x - p2.x, p3.y - p2.y);
      const s1 = d0 + d1 > 1e-9 ? d1 / (d0 + d1) : 0;
      const s2 = d1 + d2 > 1e-9 ? d1 / (d1 + d2) : 0;
      const m1x = (p2.x - p0.x) * s1;
      const m1y = (p2.y - p0.y) * s1;
      const m2x = (p3.x - p1.x) * s2;
      const m2y = (p3.y - p1.y) * s2;
      for (let j = 0; j < k; j++) {
        const t = j / k;
        const t2 = t * t;
        const t3 = t2 * t;
        const h00 = 2 * t3 - 3 * t2 + 1;
        const h10 = t3 - 2 * t2 + t;
        const h01 = -2 * t3 + 3 * t2;
        const h11 = t3 - t2;
        sx[n] = h00 * p1.x + h10 * m1x + h01 * p2.x + h11 * m2x;
        sy[n] = h00 * p1.y + h10 * m1y + h01 * p2.y + h11 * m2y;
        n++;
      }
    }
    sx[n] = path[L - 1].x;
    sy[n] = path[L - 1].y;
    n++;
    return n;
  }

  private writeBody(n: number, r: number, W: number): void {
    const sx = this.sx;
    const sy = this.sy;
    const segLen = this.segLen;
    const segDX = this.segDX;
    const segDY = this.segDY;
    const arc = this.arc;
    const pos = this.positions;
    const uv = this.uvs;

    if (n > 1) {
      for (let i = 0; i < n - 1; i++) {
        const dx = sx[i + 1] - sx[i];
        const dy = sy[i + 1] - sy[i];
        const len = Math.hypot(dx, dy);
        segLen[i] = len;
        if (len > 1e-6) {
          segDX[i] = dx / len;
          segDY[i] = dy / len;
        } else if (i > 0) {
          segDX[i] = segDX[i - 1];
          segDY[i] = segDY[i - 1];
        } else {
          segDX[i] = 1;
          segDY[i] = 0;
        }
      }
    }
    arc[0] = 0;
    for (let i = 1; i < n; i++) arc[i] = arc[i - 1] + segLen[i - 1];
    const ref = Math.max(1, r);

    for (let i = 0; i < n; i++) {
      let tx: number;
      let ty: number;
      if (n === 1) {
        tx = 1;
        ty = 0;
      } else if (i === 0) {
        tx = segDX[0];
        ty = segDY[0];
      } else if (i === n - 1) {
        tx = segDX[n - 2];
        ty = segDY[n - 2];
      } else {
        tx = segDX[i - 1] + segDX[i];
        ty = segDY[i - 1] + segDY[i];
        const tl = Math.hypot(tx, ty);
        if (tl < 1e-5) {
          tx = segDX[i];
          ty = segDY[i];
        } else {
          tx /= tl;
          ty /= tl;
        }
      }
      const nx = -ty;
      const ny = tx;
      const u = arc[i] / ref;
      const li = BODY_BASE + 2 * i;
      const ri = li + 1;
      let o = li * 2;
      pos[o] = sx[i] + nx * W;
      pos[o + 1] = sy[i] + ny * W;
      uv[o] = u;
      uv[o + 1] = 1;
      o = ri * 2;
      pos[o] = sx[i] - nx * W;
      pos[o + 1] = sy[i] - ny * W;
      uv[o] = u;
      uv[o + 1] = -1;
    }
    this.totalArc = arc[n - 1];
  }

  // Emits overlapping scale quads along the already smoothed spine. Quads are
  // written tail -> head so each scale overlaps the one behind it; one mesh
  // draws all of them for this snake.
  private writeBeads(n: number, r: number): number {
    const pos = this.beadPositions;
    const uv = this.beadUvs;
    const data = this.beadData;
    const sx = this.sx;
    const sy = this.sy;
    const arc = this.arc;
    const total = this.totalArc;
    const beadR = r * BEAD_RADIUS_FACTOR;
    const step = Math.max(1.5, r * BEAD_STEP_FACTOR);
    const ref = Math.max(1, r);
    if (n <= 1 || total < 1e-3) {
      const cx = sx[0];
      const cy = sy[0];
      for (let c = 0; c < 4; c++) {
        const ux = c === 1 || c === 2 ? 1 : -1;
        const uy = c >= 2 ? 1 : -1;
        const o = c * 2;
        pos[o] = cx + ux * beadR;
        pos[o + 1] = cy + uy * beadR;
        uv[o] = ux;
        uv[o + 1] = uy;
        data[o] = 0.5;
        data[o + 1] = 0;
      }
      return 1;
    }

    // Scales are anchored to fixed arc-length steps from the head; the final
    // tail scale rides the smoothed tail tip. When the tail grows/shrinks only
    // that last grid scale is added or removed instead of redistributing the
    // whole skin pattern along the body (which looked like a body teleport).
    let gridMax = Math.floor(total / step);
    if (gridMax + 2 > MAX_BEADS) gridMax = MAX_BEADS - 2;
    let gridCount = gridMax + 1;
    if (gridCount > 1 && total - gridMax * step < 0.25) gridCount--;
    const count = 1 + gridCount;

    let seg = n - 2;
    for (let q = 0; q < count; q++) {
      let i = 0;
      let s: number;
      let tone: number;
      if (q === 0) {
        s = total;
        tone = 0.5;
      } else {
        i = gridCount - q;
        s = i * step;
        tone = 0.25 + 0.55 * (((i * 37) % 7) / 6);
      }
      while (seg > 0 && arc[seg] > s) seg--;
      const a0 = arc[seg];
      const a1 = arc[seg + 1];
      const t = a1 - a0 > 1e-6 ? Math.max(0, Math.min(1, (s - a0) / (a1 - a0))) : 0;
      const cx = sx[seg] + (sx[seg + 1] - sx[seg]) * t;
      const cy = sy[seg] + (sy[seg + 1] - sy[seg]) * t;
      const u = s / ref;
      const base = q * 4;
      for (let c = 0; c < 4; c++) {
        const ux = c === 1 || c === 2 ? 1 : -1;
        const uy = c >= 2 ? 1 : -1;
        const o = (base + c) * 2;
        pos[o] = cx + ux * beadR;
        pos[o + 1] = cy + uy * beadR;
        uv[o] = ux;
        uv[o + 1] = uy;
        data[o] = tone;
        data[o + 1] = u;
      }
    }
    return count;
  }

  private writeCaps(n: number, angle: number, r: number, W: number): void {
    const sx = this.sx;
    const sy = this.sy;
    const segDX = this.segDX;
    const segDY = this.segDY;
    const pos = this.positions;
    const uv = this.uvs;
    const ref = Math.max(1, r);
    const headX = sx[0];
    const headY = sy[0];
    const tailX = sx[n - 1];
    const tailY = sy[n - 1];
    let headHeading: number;
    let tailHeading: number;
    if (n > 1) {
      headHeading = Math.atan2(-segDY[0], -segDX[0]);
      tailHeading = Math.atan2(segDY[n - 2], segDX[n - 2]);
    } else {
      headHeading = angle;
      tailHeading = angle + Math.PI;
    }

    const fillCap = (base: number, cx: number, cy: number, heading: number, uEdge: number) => {
      let o = base * 2;
      pos[o] = cx;
      pos[o + 1] = cy;
      uv[o] = uEdge;
      uv[o + 1] = 0;
      const start = heading - Math.PI / 2;
      const step = Math.PI / CAP_SEGMENTS;
      for (let k = 0; k < CAP_SEGMENTS + 1; k++) {
        const a = start + step * k;
        const vi = base + 1 + k;
        o = vi * 2;
        pos[o] = cx + Math.cos(a) * W;
        pos[o + 1] = cy + Math.sin(a) * W;
        uv[o] = uEdge;
        uv[o + 1] = 1;
      }
    };
    fillCap(0, headX, headY, headHeading, 0);
    fillCap(CAP_VERTS, tailX, tailY, tailHeading, this.totalArc / ref);
  }
}
