// Gameplay constants the client must share with the server. Each one is
// checked against protocol/fixtures/constants.json (written by the Go test
// TestSharedConstants) in tests/constants.test.ts, so a change on one side
// fails the tests instead of drifting silently.

/** maxBodyRadius (collisions.go): cap of the head/body and hit radius. */
export const MAX_SNAKE_RADIUS = 80;
/** orbRadius (orbs.go). */
export const ORB_RADIUS = 15;
/** orbSpeedMax (orbs.go): the u8 orb speed on the wire spans 0..ORB_SPEED_MAX. */
export const ORB_SPEED_MAX = 300;
/** orbMagnetRadius (orbs.go): magnet bonus pull radius. */
export const ORB_MAGNET_RADIUS = 200;
/** playerTurnResponse / playerTurnMaxAccel (util.go): eased player steering. */
export const TURN_RESPONSE = 10;
export const TURN_MAX_ACCEL = 42;
/** tailGrowRate / tailShrinkRate / tailGrowMaxSpeed (util.go): body length smoothing. */
export const TAIL_GROW_RATE = 8;
export const TAIL_SHRINK_RATE = 12;
export const TAIL_GROW_MAX_SPEED = 600;
/** speedResponseRate (snake.go): speed inertia. */
export const SPEED_RESPONSE_RATE = 6;
/** eatMouthFactor (food.go): eat reach = r + foodRadius + r * EAT_MOUTH_FACTOR. */
export const EAT_MOUTH_FACTOR = 0.08;
/**
 * viewHalfDiag / cameraZoomRate (util.go): the server's view radius follows
 * the camera, VIEW_HALF_DIAG / zoomFactor + a margin, with the zoom factor
 * eased at CAMERA_ZOOM_RATE; the camera must not show more than that.
 */
export const VIEW_HALF_DIAG = 1000;
export const CAMERA_ZOOM_RATE = 3;
/** minFoodColorLuma (skin_colors.go): darker corpse colours are brightened. */
export const MIN_FOOD_COLOR_LUMA = 70;

/** Orb type codes (orbType* in orbs.go); the u8 type of OrbState/OrbPickup. */
export const OrbType = {
  bomb: 0,
  speed: 1,
  slow: 2,
  reverse: 3,
  invis: 4,
  zoom: 5,
  magnet: 6,
  cake: 7,
  poop: 8,
  antiZoom: 9,
  invert: 10,
} as const;

/** Bonus durations in seconds (orb*Seconds in orbs.go). */
export const ORB_SPEED_SECONDS = 10;
export const ORB_INVIS_SECONDS = 10;
export const ORB_ZOOM_SECONDS = 10;
export const ORB_MAGNET_SECONDS = 10;
export const ORB_ANTI_ZOOM_SECONDS = 10;
export const ORB_INVERT_SECONDS = 10;
/** orbReverseFreeze: the reversed snake stands still this long. */
export const ORB_REVERSE_FREEZE_SECONDS = 1;

/** radiusForMass (util.go). */
export function snakeRadius(radiusBase: number, radiusScale: number, mass: number): number {
  return Math.min(MAX_SNAKE_RADIUS, radiusBase + radiusScale * Math.sqrt(Math.max(0, mass)));
}

/** foodRadiusForValue (food.go): pellet core radius used for eating. */
export function foodRadiusForValue(value: number): number {
  return Math.min(25, 2.5 + 4.5 * Math.max(0.1, value));
}
