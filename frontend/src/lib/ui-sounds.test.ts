import assert from "node:assert/strict";
import test from "node:test";
import { resolveInteractionSound, type SoundTargetLike } from "./ui-sounds.ts";

type MockElSpec = {
  selectors?: string[];
  attrs?: Record<string, string>;
  parent?: SoundTargetLike | null;
};

function makeEl(spec: MockElSpec = {}): SoundTargetLike {
  const selectors = new Set(spec.selectors ?? []);
  const attrs = spec.attrs ?? {};
  const el: SoundTargetLike = {
    matches(selector) {
      return selector
        .split(",")
        .map((part) => part.trim())
        .some((part) => selectors.has(part));
    },
    getAttribute(name) {
      return Object.prototype.hasOwnProperty.call(attrs, name) ? attrs[name] : null;
    },
    closest(selector) {
      if (el.matches(selector)) return el;
      return spec.parent ? spec.parent.closest(selector) : null;
    },
  };
  return el;
}

test("data-sound=none silences direct controls and nested children", () => {
  const btn = makeEl({ selectors: ["button", "[data-sound='none']"], attrs: { "data-sound": "none" } });
  const icon = makeEl({ parent: btn });
  assert.equal(resolveInteractionSound(btn), null);
  assert.equal(resolveInteractionSound(icon), null);
});

test("explicit data-sound overrides default control classification", () => {
  const refresh = makeEl({ selectors: ["button"], attrs: { "data-sound": "refresh" } });
  const theme = makeEl({
    selectors: ["[role='radio']", "[data-slot='segmented-control-item']"],
    attrs: { "data-sound": "theme-dark" },
  });
  assert.equal(resolveInteractionSound(refresh), "refresh");
  assert.equal(resolveInteractionSound(theme), "theme-dark");
});

test("switches, tabs, nav links, segments, menus and buttons resolve to distinct sounds", () => {
  const switchOn = makeEl({ selectors: ["[role='switch']"], attrs: { "aria-checked": "true" } });
  const switchOff = makeEl({ selectors: ["[role='switch']"], attrs: { "aria-checked": "false" } });
  assert.equal(resolveInteractionSound(switchOn), "switch-on");
  assert.equal(resolveInteractionSound(switchOff), "switch-off");

  const activeNav = makeEl({ selectors: ["a[href]", ".nav-item"], attrs: { "aria-current": "page" } });
  const idleNav = makeEl({ selectors: ["a[href]", ".nav-item"] });
  assert.equal(resolveInteractionSound(activeNav), null);
  assert.equal(resolveInteractionSound(idleNav), "nav");

  const smTabsList = makeEl({ selectors: ["[data-slot='tabs-list'][data-size='sm']"] });
  const smTab = makeEl({ selectors: ["[role='tab']"], parent: smTabsList });
  const pageTab = makeEl({ selectors: ["[role='tab']"] });
  const activeTab = makeEl({ selectors: ["[role='tab']"], attrs: { "aria-selected": "true" } });
  assert.equal(resolveInteractionSound(smTab), "segment");
  assert.equal(resolveInteractionSound(pageTab), "nav");
  assert.equal(resolveInteractionSound(activeTab), null);

  const segment = makeEl({ selectors: ["[role='radio']", "[data-slot='segmented-control-item']"] });
  assert.equal(resolveInteractionSound(segment), "segment");

  const menuItem = makeEl({ selectors: ["[role='menuitem']"] });
  const dangerMenuItem = makeEl({ selectors: ["[role='menuitem']"], attrs: { "data-sound": "delete" } });
  assert.equal(resolveInteractionSound(menuItem), "select");
  assert.equal(resolveInteractionSound(dangerMenuItem), "delete");

  const trigger = makeEl({ selectors: ["button", "[data-slot='dialog-trigger']"] });
  assert.equal(resolveInteractionSound(trigger), null);

  const primaryBtn = makeEl({ selectors: ["button", ".action-primary"] });
  const quietBtn = makeEl({ selectors: ["button"] });
  assert.equal(resolveInteractionSound(primaryBtn), "tap");
  assert.equal(resolveInteractionSound(quietBtn), "tap-soft");
});
