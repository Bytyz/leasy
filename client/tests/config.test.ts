import { test } from 'node:test';
import assert from 'node:assert/strict';
import { FOOD_COLORS, SKINS, corpseFoodColor, foodDisplayColor, isTooDarkFoodColor } from '../src/game/config.ts';

test('corpse food keeps snake colours and skips dark accents', () => {
  // Candy Cane (index 12): red + white alternating corpse pellets.
  const candy = 12;
  assert.equal(corpseFoodColor(candy * 2), SKINS[candy].color);
  assert.equal(corpseFoodColor(candy * 2 + 1), SKINS[candy].accent);

  // Wasp (14) and Ember (15) have very dark accents; only their bright
  // primary colour remains.
  for (const darkSkin of [14, 15]) {
    assert.ok(isTooDarkFoodColor(SKINS[darkSkin].accent!));
    assert.equal(corpseFoodColor(darkSkin * 2), SKINS[darkSkin].color);
    assert.equal(corpseFoodColor(darkSkin * 2 + 1), SKINS[darkSkin].color);
  }

  // Solid skins use the same colour for both encoded parts.
  assert.equal(corpseFoodColor(0), SKINS[0].color);
  assert.equal(corpseFoodColor(1), SKINS[0].color);

  // Ambient pellets keep the regular palette; boost crumbs and corpse
  // pellets both use the snake's bright skin colours.
  assert.equal(foodDisplayColor({ kind: 0, color: 3 }), FOOD_COLORS[3]);
  assert.equal(foodDisplayColor({ kind: 1, color: candy * 2 }), SKINS[candy].color);
  assert.equal(foodDisplayColor({ kind: 1, color: candy * 2 + 1 }), SKINS[candy].accent);
  assert.equal(foodDisplayColor({ kind: 1, color: 14 * 2 + 1 }), SKINS[14].color);
  assert.equal(foodDisplayColor({ kind: 2, color: candy * 2 + 1 }), SKINS[candy].accent);
});
