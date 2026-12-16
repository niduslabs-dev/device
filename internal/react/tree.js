(function (filter, limit) {
  if (typeof __DEV__ !== "undefined" && !__DEV__) return JSON.stringify({ error: "release" });
  var hook = globalThis.__REACT_DEVTOOLS_GLOBAL_HOOK__;
  if (!hook || !hook.renderers || !hook.getFiberRoots) return JSON.stringify({ error: "no-hook" });
  var own = Object.getOwnPropertyDescriptor;
  function read(value, depth) {
    switch (typeof value) {
      case "string":
        return value.length > 500 ? value.slice(0, 500) + "…" : value;
      case "number":
        return isFinite(value) ? value : String(value);
      case "boolean":
        return value;
      case "undefined":
        return "[undefined]";
      case "bigint":
      case "symbol":
        return String(value);
      case "function":
        return "[function]";
    }
    if (value === null) return null;
    if (own(value, "$$typeof")) return "[element]";
    if (depth === 0) return Array.isArray(value) ? "[array]" : "[object]";
    if (Array.isArray(value)) {
      var items = [];
      for (var i = 0; i < value.length && i < 10; i++) {
        var item = own(value, i);
        items.push(item && "value" in item ? read(item.value, depth - 1) : "[getter]");
      }
      if (value.length > 10) items.push("[" + (value.length - 10) + " more]");
      return items;
    }
    var out = {},
      keys = Object.keys(value);
    for (var k = 0; k < keys.length && k < 20; k++) {
      var field = own(value, keys[k]);
      if (field && "value" in field && (field.value === undefined || keys[k] === "ref")) continue;
      out[keys[k]] = field && "value" in field ? read(field.value, depth - 1) : "[getter]";
    }
    if (keys.length > 20) out["…"] = keys.length - 20 + " more keys";
    return out;
  }
  function nameOf(fiber) {
    var type = fiber.type;
    if (!type) return "";
    if (fiber.tag === 11) return type.displayName || type.render.displayName || type.render.name || "";
    return type.displayName || type.name || (fiber.elementType && fiber.elementType.displayName) || "";
  }
  function describe(fiber, name, depth) {
    var component = { depth: depth, name: name };
    if (fiber.key !== null) component.key = String(fiber.key);
    var props = read(fiber.memoizedProps || {}, 4);
    delete props.children;
    if (Object.keys(props).length) component.props = props;
    var state = [];
    if (fiber.tag === 1) {
      if (fiber.memoizedState) state.push(read(fiber.memoizedState, 4));
    } else {
      for (var node = fiber.memoizedState, n = 0; node && n < 200 && state.length < 20; node = node.next, n++) {
        var queue = node.queue;
        if (queue && (queue.dispatch || queue.getSnapshot)) state.push(read(node.memoizedState, 3));
      }
    }
    if (state.length) component.state = state;
    return component;
  }
  var composite = { 0: true, 1: true, 11: true, 15: true },
    primitives = { View: true, Text: true, TextImpl: true },
    found = [],
    omitted = 0;
  hook.renderers.forEach(function (_, id) {
    hook.getFiberRoots(id).forEach(function (root) {
      var stack = [[root.current, 0]];
      while (stack.length) {
        var top = stack.pop(),
          fiber = top[0],
          depth = top[1];
        if (fiber.sibling) stack.push([fiber.sibling, depth]);
        if (fiber.tag === 22 && fiber.memoizedState !== null) continue;
        var name = composite[fiber.tag] ? nameOf(fiber) : "";
        if (!filter && primitives[name]) name = "";
        if (name && (!filter || name.toLowerCase().indexOf(filter) >= 0)) {
          if (found.length < limit) found.push(describe(fiber, name, filter ? 0 : depth));
          else omitted++;
        }
        if (fiber.child) stack.push([fiber.child, name ? depth + 1 : depth]);
      }
    });
  });
  return JSON.stringify({ components: found, omitted: omitted });
})
