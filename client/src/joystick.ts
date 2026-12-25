// Virtual steering joystick shown over the radar on touch devices.
export const JOYSTICK_MAX_RADIUS_RATIO = 0.27;
export const JOYSTICK_DEADZONE_RATIO = 0.14;

export interface JoystickSample {
  dx: number;
  dy: number;
  angle: number | null;
}

/** Clamps a pointer position to the joystick radius and returns its direction. */
export function sampleJoystick(
  clientX: number,
  clientY: number,
  centerX: number,
  centerY: number,
  maxRadius: number,
): JoystickSample {
  const rawX = clientX - centerX;
  const rawY = clientY - centerY;
  const distance = Math.hypot(rawX, rawY);
  if (distance < 1e-6 || maxRadius <= 0) return { dx: 0, dy: 0, angle: null };
  const scale = distance > maxRadius ? maxRadius / distance : 1;
  const angle =
    distance >= maxRadius * JOYSTICK_DEADZONE_RATIO ? Math.atan2(rawY, rawX) : null;
  return { dx: rawX * scale, dy: rawY * scale, angle };
}

export class Joystick {
  private pointerId: number | null = null;
  private readonly root: HTMLElement;
  private readonly knob: HTMLElement;
  private readonly onAngle: (angle: number) => void;

  constructor(root: HTMLElement, knob: HTMLElement, onAngle: (angle: number) => void) {
    this.root = root;
    this.knob = knob;
    this.onAngle = onAngle;
    this.root.addEventListener('pointerdown', this.handleDown);
    this.root.addEventListener('pointermove', this.handleMove);
    this.root.addEventListener('pointerup', this.handleEnd);
    this.root.addEventListener('pointercancel', this.handleEnd);
    this.root.addEventListener('lostpointercapture', this.handleEnd);
    this.root.addEventListener('contextmenu', (event) => event.preventDefault());
  }

  /** Returns the knob to the center and forgets any active touch. */
  reset(): void {
    this.pointerId = null;
    this.root.classList.remove('active');
    this.knob.style.transform = 'translate(-50%, -50%)';
  }

  private handleDown = (event: PointerEvent): void => {
    if (event.pointerType === 'mouse' && event.button !== 0) return;
    if (this.pointerId !== null) return;
    event.preventDefault();
    event.stopPropagation();
    this.pointerId = event.pointerId;
    try {
      this.root.setPointerCapture(event.pointerId);
    } catch {
      // Pointer capture can fail if the pointer was already released.
    }
    this.root.classList.add('active');
    this.update(event);
  };

  private handleMove = (event: PointerEvent): void => {
    if (event.pointerId !== this.pointerId) return;
    event.preventDefault();
    event.stopPropagation();
    this.update(event);
  };

  private handleEnd = (event: PointerEvent): void => {
    if (event.pointerId !== this.pointerId) return;
    event.stopPropagation();
    this.reset();
  };

  private update(event: PointerEvent): void {
    const rect = this.root.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return;
    const maxRadius = Math.min(rect.width, rect.height) * JOYSTICK_MAX_RADIUS_RATIO;
    const sample = sampleJoystick(
      event.clientX,
      event.clientY,
      rect.left + rect.width / 2,
      rect.top + rect.height / 2,
      maxRadius,
    );
    this.knob.style.transform = `translate(-50%, -50%) translate(${sample.dx}px, ${sample.dy}px)`;
    if (sample.angle !== null) this.onAngle(sample.angle);
  }
}
