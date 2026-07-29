# CPA `auto` 智能模型路由插件

`model-auto-router` 是面向 CLIProxyAPI v7 的原生动态库插件。启用并配置四个模型后，CPA 的 `/v1/models` 会出现独立模型 `auto`；客户端只需把请求中的 `model` 设置为 `auto` 或 `auto(...)`，插件就会自动选择简单、常规或复杂处理模型。

## 兼容性 / Compatibility

| 组件 | 支持范围 |
| --- | --- |
| CLIProxyAPI | v7，C ABI v1，RPC Schema v2 |
| Go | 1.26，启用 CGO |
| 请求协议 | `openai`、`openai-response` |
| 平台动态库 | macOS `.dylib`、Linux/FreeBSD `.so`、Windows `.dll` |

### 预构建平台

在 GitHub Actions 页面手动运行 `Build and release plugins` 可以验证并生成临时构建产物；推送 `v*` 标签后，GitHub Actions 会自动构建并创建 Release，不需要在本地下载或重新上传产物。

| CPA 操作系统 | CPA 架构标识 | 插件压缩包 | 状态 |
| --- | --- | --- | --- |
| Darwin | `arm64` | `model-auto-router_<版本>_darwin_arm64.zip` | 支持 |
| Darwin | `amd64` | `model-auto-router_<版本>_darwin_amd64.zip` | 支持 |
| Linux | `arm64` | `model-auto-router_<版本>_linux_arm64.zip` | 支持 |
| Linux | `amd64` | `model-auto-router_<版本>_linux_amd64.zip` | 支持 |
| FreeBSD | `arm64` | 无 | 不支持；Go 1.26 不支持 `freebsd/arm64` 的 `-buildmode=c-shared` |
| FreeBSD | `amd64` | `model-auto-router_<版本>_freebsd_amd64.zip` | 支持 |
| Windows | `arm64` | `model-auto-router_<版本>_windows_arm64.zip` | 支持 |
| Windows | `amd64` | `model-auto-router_<版本>_windows_amd64.zip` | 支持 |

每个 Release 还会包含 `checksums.txt`。压缩包命名和校验文件与 CPA v7 插件商店的 GitHub Release 安装协议一致。

选择插件包时只匹配 CPA 包名中的操作系统和 CPU 架构；CPA 版本号不需要与插件版本号相同，也不需要为同一平台的普通包和 `_no-plugin` 包重复构建插件。不过，动态插件只能由启用了插件能力的 CPA 程序加载，`_no-plugin` CPA 程序本身不能安装本插件。

## 快速开始 / Quick Start

```bash
make build
cp dist/darwin-arm64/model-auto-router.dylib /path/to/CLIProxyAPI/plugins/model-auto-router.dylib
```

把 [config.example.yaml](./config.example.yaml) 中 `model-auto-router` 的配置合并到 CPA 配置文件，替换四个模型名称并重启 CPA。随后调用 `/v1/models`，确认结果中出现 `auto`。

插件管理页中的插件名称、字段说明和 `auto` 模型说明均为中文。CPA v7 当前的插件配置协议没有动态模型选择字段，只支持字符串、数字、布尔、枚举、数组和对象，因此四个模型配置使用可直接保存任意模型名称的字符串输入框；这样不会把模型列表写死，也不会因模型新增或删除导致配置失效。

## 工作原理 / Architecture

当前主流且性价比较好的自动选模方式不是单独依赖关键词，也不是每个请求都先调用大模型，而是分层级联：

1. 先按图片等硬能力过滤不可用模型；
2. 用长度和关键词处理明显请求，避免判断费用；
3. 只把模糊请求交给便宜、快速、JSON 输出稳定的判断模型；
4. 判断失败或置信度不足时走常规模型；
5. 保存完整路由证据，用真实运行数据训练更小的专用判断模型。

本插件实现的正是这套“能力过滤 → 快速规则 → 判断模型 → 安全降级”策略，并且不把任何具体厂商或模型名称写死在代码中。

```mermaid
flowchart TD
    A["客户端请求 auto / auto(...)"] --> B["解析完整 Chat 或 Responses 请求"]
    B --> C{"图片能力是否可用？"}
    C -->|"否"| X["返回明确的视觉能力错误"]
    C -->|"是或纯文本"| D{"长度或关键词规则命中？"}
    D -->|"是"| E["确定 simple / standard / complex 档位"]
    D -->|"否"| F["调用 classifier_model"]
    F -->|"有效且置信度足够"| E
    F -->|"失败、无效或低置信度"| G["使用配置的 fallback 档位"]
    G --> E
    E --> H["通过 host.model.execute 或流式回调执行处理模型"]
    H --> I["返回实际模型响应并追加每日 JSONL"]
```

## 项目概览 / Overview

### 功能 / Features

- 注册 `auto`，仅拦截 `auto` 和 `auto(...)`；其他模型不受影响。
- 支持 OpenAI Chat Completions 和 Responses。
- 支持非流式、SSE 流式、工具定义、历史消息和图片输入。
- 保留 `auto(...)` 后缀，例如 `auto(high)` 选择 `worker(high)`。
- 完整保存收到的请求 JSON、判断提示词、判断原始输出、最终回答、流式事件、usage、耗时、TTFT 和错误。
- 不记录 Authorization、Cookie、CPA API Key 等认证请求头；请求正文按配置原样保存，不自动脱敏。
- 提供 JSONL 训练集导出器，支持成功过滤、置信度过滤、分类器标签过滤、去重和稳定 90/10 划分。
- 后续专用判断模型可以只输出 `{"tier":"simple|standard|complex"}`；插件会直接接受，无需改代码。

## 路由规则

默认规则如下：

- 命中 `force_complex_keywords` 或文本达到 `1000` 字符：复杂档。
- 命中 `force_simple_keywords`：简单档，但复杂关键词和复杂长度规则优先。
- 无图片、无工具且文本不超过 `120` 字符：简单档。
- 其他请求：调用 `classifier_model`。
- 判断置信度低于 `0.65`、输出无效或调用失败：常规档。
- 图片请求只会选择标记为支持视觉的处理模型；完全没有可用视觉模型时返回明确的 `400` 错误。

判断模型只收到最多 `classifier_max_chars` 个字符的规范化请求 JSON，图片 URL/base64 会被占位符替换。训练事件中的原始请求不受这个在线截断影响。

## 配置

把 [config.example.yaml](./config.example.yaml) 中的四个模型替换为 CPA 当前可以正常路由的模型名称：

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    model-auto-router:
      enabled: true
      priority: 100

      classifier_model: "your-fast-json-model"
      simple_model: "your-cheap-model"
      standard_model: "your-balanced-model"
      complex_model: "your-strongest-model"
```

四个模型必须全部配置，且任何一个都不能是 `auto`。模型选择建议：

- `classifier_model`：最便宜、延迟低、遵循 JSON 指令稳定的模型；它只做三分类。
- `simple_model`：适合翻译、短问答、抽取、简单改写等低成本工作。
- `standard_model`：日常默认模型，也是判断失败时的安全降级模型。
- `complex_model`：能力最强、价格最高的模型，用于长上下文、架构、复杂调试和高难推理。

## 安装 / Installation

推荐从 GitHub Release 下载与 CPA 操作系统、架构匹配的 ZIP 压缩包，解压后把其中的动态库复制到 CPA 配置的插件目录。动态库基础名必须保持为 `model-auto-router`。

维护者发布新版本时只需推送版本标签，例如：

```bash
git tag v0.1.3
git push origin v0.1.3
```

GitHub Actions 会负责跨平台编译、压缩、生成 SHA-256 校验文件和创建 GitHub Release；不需要把 Actions 产物下载到本地再上传。

需要自行构建时，要求 Go 1.26 和启用 CGO。直接运行：

```bash
make build
```

产物位于：

```text
dist/<goos>-<goarch>/model-auto-router.dylib  # macOS
dist/<goos>-<goarch>/model-auto-router.so     # Linux / FreeBSD
dist/<goos>-<goarch>/model-auto-router.dll    # Windows
```

把动态库复制到 CPA 配置的插件目录，文件基础名必须是 `model-auto-router`：

```bash
cp dist/darwin-arm64/model-auto-router.dylib /path/to/CLIProxyAPI/plugins/model-auto-router.dylib
```

也可以指定目录执行安装目标：

```bash
make install CPA_PLUGIN_DIR=/path/to/CLIProxyAPI/plugins
```

重启 CPA 后检查：

```bash
curl http://127.0.0.1:8317/v1/models
```

配置完整时，结果中应出现 `auto`。

## API 与请求示例 / API

Chat Completions：

```bash
curl http://127.0.0.1:8317/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer <CPA_API_KEY>' \
  -d '{"model":"auto","messages":[{"role":"user","content":"解释这段错误日志"}]}'
```

Responses：

```bash
curl http://127.0.0.1:8317/v1/responses \
  -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer <CPA_API_KEY>' \
  -d '{"model":"auto","instructions":"回答要简洁","input":"你好"}'
```

最终响应中的 `model` 会被设置为实际选中的处理模型。打开 `emit_decision_headers` 后，还会返回请求 ID、档位、模型和判断来源响应头。

## 训练数据

默认每天写入一个文件：

```text
data/model-auto-router/events-2026-07-29.jsonl
```

目录权限为 `0700`，文件权限为 `0600`。单条记录未超过 `training_max_body_bytes` 时完整保存；超限才会标记 `record_truncated` 并缩减大字段。

`raw_request` 会保留客户端请求正文中的 system、developer、instructions、历史、工具和图片。`classifier_request` 会保留插件自身实际使用的系统提示词。CPA ABI 没有暴露模型服务端私有隐藏提示词，因此服务端未出现在请求体中的内部提示词无法由本插件记录。

如果不希望在训练文件中保存图片 URL/base64，可设置：

```yaml
training_include_images: false
```

除此之外，插件不会自动清洗请求正文。

## 导出最简单的训练集

建议先积累一段时间的数据，再只导出高置信度、由判断模型产生且最终执行成功的样本：

```bash
go run ./cmd/export-training \
  --input data/model-auto-router \
  --output data/model-auto-router/export \
  --classifier-only \
  --min-confidence 0.8
```

输出文件：

```text
router-train.jsonl
router-eval.jsonl
rejected.jsonl
```

推荐的最简单训练流程：

1. 用 `router-train.jsonl` 微调一个便宜的小型指令模型；
2. 训练目标只输出 `{"tier":"..."}`，不要绑定具体模型名；
3. 用 `router-eval.jsonl` 检查三档准确率和复杂任务漏判率；
4. 把 CPA 配置中的 `classifier_model` 改为训练后的模型；
5. 保留三档处理模型配置不变，继续收集新数据并周期性重训。

## 开发与验证 / Development

```bash
make test
make race
make vet
make build
```

## 许可证 / License

TODO：当前仓库尚未提供许可证文件；如需对外发布或分发二进制，请先补充明确的开源或私有使用许可证。
