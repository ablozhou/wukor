<p align="center">
  <img src="imgs/logo.png" alt="Wukor logo" width="112" />
</p>

<h1 align="center">Wukor Product Requirements</h1>

<p align="center">
  <a href="PRD_CN.md"><img src="https://img.shields.io/badge/Language-%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-blue.svg" alt="简体中文"></a>
</p>

## 1. Why Wukor?

Plugin independence is a core requirement. An application using only file sync must be able to build without unrelated business packages, optional runtimes or an artifact downloader. Plugin authors can version their own modules independently. Hosts can select eager startup or defer resource acquisition until an authorized call. The [file sync test](../examples/filesync/plugin/plugin_test.go) and CI dependency checks cover this requirement.

**Wukor is an embeddable, multi-language plugin system. Applications call plugins by capability, while administrators select implementations and execution locations per workspace.** The same interface can be bound to an in-process Go component or a local subprocess, and can be extended to in-process WASM and remote plugin services. Switching between compatible implementations does not require changes to business call sites.

Existing plugin systems each have strengths. Cordis manages service dependencies and lifecycle; Pluggy organizes multiple hooks; HashiCorp go-plugin manages local subprocesses; Extism runs WebAssembly (WASM) plugins; and VS Code supports remote extension hosts.

**The gap in existing solutions is unified management across execution modes.** When using several of these systems, an application must still determine which implementations are interchangeable, whether existing authorization can be retained, and which callers will be affected if a replacement fails.

| Application need | Existing capabilities to reuse | What Wukor unifies |
| --- | --- | --- |
| Let plugins written in different languages implement the same extension point | Existing Go libraries, Python modules and executables | Match by capability name and interface version, list replaceable implementations, and explain incompatibilities |
| Run the same capability in different locations | Local process management, WASM runtimes, cross-language RPC and existing service interfaces | Register and select execution modes uniformly; preview execution location, permission changes and affected callers before switching |
| Let multiple applications and workspaces use plugins independently | Existing plugin packages, business interfaces and authorization services | Manage instances, configuration and permissions separately; check dependencies, trace calls and report failure scope uniformly |

**Interface compatibility does not imply permission to run.** When switching from a local implementation to a remote service, the business interface remains unchanged, while administrators can see whether data leaves the machine and decide whether to allow the change.

### 1.1 Wukor's place in a product

Wukor is embedded in the host application between business modules and plugins. Business modules call by capability; Wukor selects the target instance using the current workspace configuration and authorization. The four paths in the diagram are alternative execution locations; any one call uses only the selected path.

![Go application calling Native, Process, WASM and Remote runtimes through Wukor Core](imgs/wukor-plugin-topology.svg)

Arrows show call direction; the labels below list example interfaces or technologies for each execution mode. WASM and remote plugins are extension targets.

| Plugin location | Where the code runs | Behavior when the instance is disabled |
| --- | --- | --- |
| Native Go plugin | In the host process alongside business modules and Wukor | Revoke registration, notify the plugin to stop and clean up resources; the host continues running |
| Local process plugin | In a separate subprocess on the same machine | Stop the managed subprocess; other plugins continue running |
| In-process WASM plugin | In a WASM runtime within the host process | Release the module instance while retaining a runtime used by other instances |
| Remote plugin | In a separate service on another machine | Remove the local binding and release the connection; the shared remote service continues running |

## 2. User tasks

| User | Task | Expected result |
| --- | --- | --- |
| Application developer | Define extension points and call conforming plugins | Business code uses only agreed input, output and error types; it does not handle Go and Python separately |
| Plugin developer | Develop, test and publish a reusable plugin | The same package can be used by multiple applications that follow the same capability contract |
| Application administrator | Select plugins, configure parameters and authorize them per workspace | Preview effective configuration, dependencies and permissions before enabling; locate configuration errors |
| Operations engineer | Diagnose startup failures, timeouts, abnormal exits and resource use | Trace a request to an instance, determine impact, and stop or restart a faulty instance independently |

## 3. Comparison with existing plugin systems

The comparison covers publicly provided features. **Supported** means directly available; **Partial** means only part of the requirement is covered; **Adapter** means an additional wrapper, bridge or runtime is needed; **—** means no directly provided feature was identified.

**The Wukor column describes requirements, not implemented features.** “Target” means a product requirement; “Extension target” means an optional future capability. “go-plugin” refers to HashiCorp go-plugin, and “Go standard library” refers to Go's built-in `plugin` package. Only framework features and public SDKs are compared; integrations written by an application are not counted as native support.

### 3.1 Plugin languages and execution modes

| Plugin capability | Wukor | Cordis | Go standard library | go-plugin | Pluggy | Extism | VS Code |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Embed in a custom Go application | **Target** | Adapter | Supported | Supported | Adapter | Supported | — |
| Plugins written in Go | **Target** | Adapter | Supported | Supported | Adapter | Supported, compiled to WASM | Adapter |
| Plugins written in Python | **Target** | Adapter | — | Supported, via gRPC | Supported | Supported, compiled to WASM | Adapter |
| Run native Go code directly in-process | **Target** | — | Supported, platform-limited | — | — | — | — |
| Load WASM plugins in-process | **Extension target** | Adapter | — | — | Adapter | Supported | Partial, requires extension loading |
| Host-managed standalone local process plugins | **Target** | Adapter | — | Supported | Adapter | — | Partial, shared extension host |
| Remote plugin executing on another machine | **Extension target** | Adapter | — | — | Adapter | — | Supported, remote extension host |
| Register a separately deployed remote service as a plugin | **Extension target** | Adapter | — | — | Adapter | — | Adapter |
| Switch in-process and out-of-process implementations by configuration | **Target** | Adapter | — | — | Adapter | — | — |

**Language and execution mode are separate dimensions.** Compiling Go to WASM, running a Go executable, and calling in-process Go code are three different capabilities. Cordis's native plugins target JavaScript/TypeScript; using Go programs or WASM modules requires additional wrapping.

**Remote plugins are classified by where their code executes.** A plugin downloaded over the network and executed locally is a local plugin. go-plugin uses RPC to manage local subprocesses. VS Code can place extensions in a remote extension host. Wukor's remote extension target lets an application select an already deployed plugin service without starting that plugin's executable locally.

### 3.2 Plugin composition and runtime management

| Plugin capability | Wukor | Cordis | Go standard library | go-plugin | Pluggy | Extism | VS Code |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Declare and resolve plugin or service dependencies | **Target** | Supported | — | — | — | — | Supported, by extension ID |
| Match implementations by capability name and interface version | **Target** | Partial, by service name | — | — | — | — | — |
| Check the full dependency graph and report cycles before startup | **Target** | — | — | — | — | — | — |
| Independent configuration and authorization per workspace | **Target** | Partial, scopes | — | — | — | Partial, instance configuration | Partial, workspace configuration |
| Call multiple handlers for an extension point in order, with early exit | **Target** | Supported | — | — | Supported | — | — |
| Automatically clean up registered resources on disable | **Target** | Supported | — | Partial, subprocess | Partial, unregister hooks | Partial, release instances | Supported |
| Preview dependency, permission and data-destination changes before switching | **Target** | — | — | — | — | — | — |
| Uniform authorization and error classification across execution modes | **Target** | — | — | — | — | — | — |

go-plugin supports communication-protocol version negotiation. A protocol version only indicates whether peers can exchange messages. A capability interface version also constrains business inputs, outputs and errors. Both must be checked separately to determine whether an implementation can replace another.

## 4. Product requirements

### 4.1 Plugin management and execution

| ID | Feature | Description |
| --- | --- | --- |
| A01 | Explicit registration and configuration validation | Register plugin ID, release, execution mode, provided capabilities, dependencies, configuration fields and requested permissions. Allow multiple instances of one plugin. Before startup, detect duplicate instance IDs, unknown fields, missing required values and invalid values, identifying the exact configuration path. |
| A02 | Dependency resolution and binding | Match providers by capability name and interface version. Automatically bind a single candidate; require an explicit choice when there are multiple candidates. Before starting any related instance, report missing required dependencies, version conflicts and dependency-cycle paths. Mark missing optional dependencies as unavailable. |
| A03 | Lifecycle and rollback | Support enable, disable, restart, replace and remove. Providers become ready before consumers start. On startup failure, clean up the failed instance and stop newly started, no-longer-used instances in reverse order. Repeated close calls clean up only once. |
| A04 | Scope and resource ownership | Manage instances, configuration, permissions and subscriptions by application, workspace and session. A child can access only services explicitly shared by its parent. Closing a scope rejects new calls, cancels in-flight work, releases private resources and reports cleanup timeouts without interrupting other scopes. |
| A05 | Pre-call checks and authorization | Distinguish capabilities provided by plugins, capabilities callers may use and host resources plugins may access. Children cannot expand parent grants. Any required check that is denied, missing, fails or times out must prevent delivery of business data. |
| A06 | Hooks and events | Run pre-call hooks in host-defined order and stop at the first denial. Allow subscriptions to lifecycle changes, configuration updates, completed/failed calls and authorization denials. Subscriber failures must not change the original operation; after unsubscribe, no new events are delivered. |
| A07 | Diagnostics and errors | Query dependency graphs, bindings, scopes, instance status and recent failure reasons. Trace the selected plugin, release, duration and outcome by request ID. Distinguish configuration, dependency, permission, version, cancellation, timeout, unavailable and execution errors. Do not record business payloads, secrets or full configuration by default. |
| A08 | Offline operation and developer experience | Use built-in and local-process plugins through local configuration without deploying a management service. Provide a minimal host, plugin template and examples for successful calls and missing dependencies so authors can verify reuse across compatible applications. |

### 4.2 Multi-language and out-of-process plugins

| ID | Feature | Description |
| --- | --- | --- |
| B01 | Select execution mode | Plugins declare supported modes and platforms; administrators select implementations from host-approved entries. Configuration can switch between registered in-process Go plugins and local-process plugins without changing call sites or recompiling the host. Unsupported modes fail explicitly; there is no silent fallback. |
| B02 | Startup, handshake and protocol version | Start only the selected, approved local program. Confirm that the connection belongs to this startup instance; check communication-protocol and capability-interface versions separately. Reclaim the subprocess on validation failure or timeout and never expose an instance before it is ready. |
| B03 | Unified call semantics | Use consistent input constraints, request IDs, deadlines, cancellation, results and error categories across languages and execution modes. If a call times out or is interrupted and completion cannot be confirmed, report an unknown outcome and do not retry automatically. |
| B04 | Faults and exit | Detect subprocess crashes, hangs and invalid messages; mark instances unavailable promptly and finish calls within the agreed deadline. On normal disable, request exit first, then terminate and confirm the managed subprocess after the grace period without affecting unrelated processes. |
| B05 | SDK and conformance tests | Provide Go host/plugin interfaces, a Python plugin SDK, versioned protocol documentation and shared test cases. Plugin authors should not implement process handshakes themselves. Cover empty values, non-ASCII text, oversize input, denial, cancellation, timeout, version conflict and abnormal exit; report verified environments and interface versions. |

### 4.3 Feature notes

**Capabilities and versions (A01, A02, B02)**

`text.redact.v1` denotes version 1 of a text-redaction interface. A plugin release identifies an implementation, the communication-protocol version determines whether peers can exchange messages, and the capability-interface version determines input, output and error compatibility. Display and validate all three separately.

**Configuration and switching (A01, A03, B01)**

Administrators can preview effective values, selected instances, dependency changes, permission changes and affected callers without starting plugins. Mark changes that require restart. If an instance supports live reload, retain the old configuration when validating the new one fails. List conditions that can only be checked after startup separately.

**Permissions and execution boundaries (A04, A05, B04)**

Wukor checks operations performed through host-controlled interfaces. Native plugins accessing system resources directly remain subject to operating-system permissions. Local subprocesses can be terminated independently; in-process Go code must cooperate with cancellation. A separate process alone does not provide security isolation.

**Optional execution locations (B01, B03)**

In-process WASM and remote plugins use the same capability interface and error categories. WASM plugins declare required host functions and resource limits. Remote plugins verify service identity and interface version. If a switch sends data to a new endpoint, show the destination and data categories in advance and require authorization before sending.

## 5. Reuse of plugins and components

| Reusable asset | Reuse method | Conditions |
| --- | --- | --- |
| Existing Wukor plugin | Register the same package in multiple applications and configure separate instances | Applications accept the same capability-interface version; runtime and permissions are suitable |
| Existing Go library | Wrap existing business functions as an in-process plugin | Add capability declarations, configuration validation and required cleanup |
| Existing Python module or CLI | Use the Python SDK or an adapter to receive requests, call existing logic and return results | Map inputs, outputs, errors and cancellation to the capability contract |
| Existing HashiCorp go-plugin plugin | Reuse its subprocess interface through an adapter | The adapter understands the specific service interface, startup requirements and protocol version |
| Existing WASM module and runtimes such as Extism | Reuse compatible module logic and runtime loading | Validate exports, data format, host functions and resource limits |
| Deployed remote service | Register service operations as plugin capabilities through a compatible interface or adapter | Specify service identity, authorization, data destination and timeout behavior |
| Communication components such as gRPC | Reuse cross-language calls, deadlines and cancellation notification | Callers in different languages must see consistent outcomes and error categories |

Administrators should be able to distinguish plugins that work directly, require adaptation or are unsupported in the current environment. For adapted plugins, identify the missing interfaces or runtime conditions.

## 6. Example scenarios and expected outcomes

### 6.1 One plugin used by two applications

A document-export application and a log-processing application both need text redaction. The developer registers the same plugin package in each application, masking identity numbers in documents and access tokens in logs. Each application uses its own rules; the plugin author maintains only one codebase.

### 6.2 Replace the implementation in one workspace only

Workspaces A and B initially share a built-in redaction plugin. An administrator selects an already registered Python implementation for B. The preview lists only B and its affected callers. After publication, A continues using the original implementation and B's call records show the new instance; neither workspace needs changes to its export code.

### 6.3 Authorization fails before export

A user starts an export, but a required authorization check times out. The target plugin receives zero requests, and the application receives a denial and stops the export. The administrator can locate the timed-out check by request ID; diagnostic records contain no original text.

### 6.4 External plugin exits during processing

A Python plugin exits unexpectedly after receiving a request. The application receives an unavailable error within the deadline and learns that the operation's outcome is unknown. Wukor does not replay the request automatically. The administrator can restart that instance independently while other workspaces continue processing.
