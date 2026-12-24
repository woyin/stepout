package scriptvm

import "github.com/dop251/goja"

// statusErrors 将脚本驱动状态映射为固定的哨兵错误。
var statusErrors = map[string]error{
	"ok":        nil,
	"missing":   ErrMissingEntry,
	"rejected":  ErrPromiseRejected,
	"pending":   ErrPromisePending,
	"type":      ErrInvalidResult,
	"serialize": ErrInvalidResult,
}

// bootstrapScript 初始化受控全局对象并隐藏内部 YAML 桥接函数。
const bootstrapScript = `(function (root) {
  var loadYaml = root.__scriptvm_yaml_load__;
  var dumpYaml = root.__scriptvm_yaml_dump__;
  delete root.__scriptvm_yaml_load__;
  delete root.__scriptvm_yaml_dump__;
  var yamlApi = {
    safeLoad: function (text) {
      return JSON.parse(loadYaml(String(text)));
    },
    safeDump: function (value) {
      var encoded = JSON.stringify(value);
      if (typeof encoded !== "string") {
        encoded = "null";
      }
      return dumpYaml(encoded);
    }
  };
  root.ProxyUtils = { yaml: yamlApi };
  root.yaml = yamlApi;
  root.$arguments = {};
  root.$options = {};
  var noop = function () {};
  root.console = { log: noop, info: noop, warn: noop, error: noop, debug: noop };
})(this);`

// driverScript 调用脚本入口，驱动 Promise 微任务并标记结果状态。
const driverScript = `(function (root) {
  root.__scriptvm_status__ = "running";
  root.__scriptvm_output__ = "";
  function finish(value) {
    try {
      var encoded = JSON.stringify(value);
      if (typeof encoded !== "string") {
        root.__scriptvm_status__ = "type";
        return;
      }
      root.__scriptvm_output__ = encoded;
      root.__scriptvm_status__ = "ok";
    } catch (error) {
      root.__scriptvm_status__ = "serialize";
    }
  }
  try {
    var fn = null;
    if (typeof operator === "function") {
      fn = operator;
    } else if (typeof filter === "function") {
      fn = filter;
    }
    if (fn === null) {
      root.__scriptvm_status__ = "missing";
      return;
    }
    var proxies = JSON.parse(root.__scriptvm_input__);
    var result = fn(proxies);
    var isObject = result !== null && (typeof result === "object" || typeof result === "function");
    if (isObject && typeof result.then === "function") {
      root.__scriptvm_status__ = "pending";
      Promise.resolve(result).then(finish, function () {
        root.__scriptvm_status__ = "rejected";
      });
      return;
    }
    finish(result);
  } catch (error) {
    root.__scriptvm_status__ = "exception";
  }
})(this);`

// setupRuntime 创建受限执行环境并安装受控全局函数。
func setupRuntime(vm *goja.Runtime) error {
	vm.SetMaxCallStackSize(maxCallStackDepth)
	if err := installNativeFunctions(vm); err != nil {
		return err
	}
	_, err := vm.RunString(bootstrapScript)
	return err
}

// installNativeFunctions 安装白名单 Go 函数并显式隐藏 Node 原生模块入口。
func installNativeFunctions(vm *goja.Runtime) error {
	entries := []struct {
		name  string
		value any
	}{
		{"b64e", b64Encode(vm)},
		{"b64d", b64Decode(vm)},
		{"__scriptvm_yaml_load__", yamlSafeLoad(vm)},
		{"__scriptvm_yaml_dump__", yamlSafeDump(vm)},
		{"require", goja.Undefined()},
		{"module", goja.Undefined()},
		{"exports", goja.Undefined()},
		{"process", goja.Undefined()},
		{"__dirname", goja.Undefined()},
		{"__filename", goja.Undefined()},
	}
	for _, entry := range entries {
		if err := vm.Set(entry.name, entry.value); err != nil {
			return err
		}
	}
	return nil
}
