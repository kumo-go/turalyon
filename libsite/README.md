# libsite
================

## modules
1. action — 被 model 引用，暂定不迁移
2. conf — 被 model 引用，暂定不迁移
3. edition — 被 model 引用，暂定不迁移
4. email — 被 model 引用，暂定不迁移
5. form — 被 model 引用，暂定不迁移
6. i18n — 被 model 引用，暂定不迁移
7. mcp — 被 model 引用，暂定不迁移
8. notification — 被 model 引用，暂定不迁移
9. pp — 被 model 引用，暂定不迁移
10. proxy — 被 model 引用，暂定不迁移
11. upgrade — 被 model 引用，暂定不迁移
12. util — 被 model 引用，暂定不迁移
13. sync_v2
14. deployment
15. authz
16. captcha
17. ldap
18. radius
19. mcpself
20. rule
21. scan
22. scim
23. routers
24. controllers
25. service

------------------------

# User 身份模型与业务扩展拆分设计

## 1. 设计目标

当前 `libsite/model.User` 同时承担系统身份管理和部分业务数据管理职责，导致身份系统与商品、订单、交易等业务模块产生耦合。

本次改造的目标是：

1. `libsite/model` 继续负责 Turalyon 系统级用户身份。
2. `libtly` 负责用户相关的自定义业务数据和业务能力。
3. 业务模块通过稳定的用户身份接口识别用户，不直接依赖 `*model.User`。
4. 用户账户、购物车等独立业务领域拥有自己的数据结构和服务接口。
5. 明确系统核心与业务扩展之间的依赖方向，避免反向依赖。

核心原则：

**系统用户回答“用户是谁”，业务模块负责“用户在业务系统中有什么数据、能做什么业务操作”。**

本设计不创建第二套用户身份系统，也不复制 Turalyon 的完整 User 模型。

## 2. 总体职责划分

### 2.1 libsite/model：系统身份模型

负责用户作为认证系统主体的身份、资料、状态和安全信息。

主要包括：

- 用户身份标识。
- 用户名、邮箱、手机号。
- 密码及认证凭证。
- 基础用户资料。
- 用户启用、禁用、删除状态。
- 角色、权限、组织和用户组关系。
- MFA、WebAuthn 等认证安全信息。
- OAuth、SAML 等身份关联信息。
- 登录时间、登录 IP 等系统审计信息。

系统身份模型继续由 Turalyon 负责维护。

### 2.2 libtly：用户业务扩展

负责用户在业务系统中的数据和操作。

主要包括：

- 用户账户。
- 账户余额及授信额度。
- 账户交易流水。
- 用户购物车。
- 积分、声望、排名等业务扩展信息。

这些数据使用系统用户标识关联，但不直接嵌入系统 User 结构体。

### 2.3 接口层：用户上下文

业务模块只获取完成业务所需要的最小用户信息。

接口不返回完整的系统 User，也不暴露密码、Token、MFA 等认证信息。

## 3. User 字段归属

### 3.1 保留在 libsite/model.User

| 字段或信息 | 归属理由 |
|---|---|
| Owner、Name、Id | 系统用户身份标识 |
| Password、PasswordSalt、PasswordType | 认证凭证 |
| Email、Phone、Verified | 身份联系及验证 |
| DisplayName、FirstName、LastName | 基础用户资料 |
| Avatar、Homepage、Bio | 基础用户资料 |
| IsAdmin、IsForbidden、IsDeleted | 系统用户状态 |
| Roles、Permissions、Groups | 系统授权关系 |
| WebauthnCredentials | WebAuthn 认证 |
| TotpSecret、RecoveryCodes | MFA 安全信息 |
| ManagedAccounts、MfaAccounts | 身份及认证管理 |
| AccessToken、OriginalToken | 外部身份认证凭证 |
| ThirdPartyLinks | 第三方身份关联 |
| ApplicationScopes | OAuth 授权记录 |
| CreatedIp、LastSigninTime、LastSigninIp | 系统登录审计 |

以上是按职责作出的初步归属。最终仍需结合当前代码中的读写位置和实际用途核对。

### 3.2 迁移到 libtly

| 当前字段 | 目标领域 | 说明 |
|---|---|---|
| Balance | Account | 用户账户余额 |
| BalanceCredit | Account | 账户授信额度 |
| BalanceCurrency | Account | 账户记账币种 |
| Cart | Cart | 用户购物车 |
| Score | UserExtension | 业务积分，需确认用途 |
| Karma | UserExtension | 业务声望 |
| Ranking | UserExtension | 业务排名 |

`Currency` 需要单独检查使用场景，不能直接与账户记账币种混为一谈。

`Custom`、`Custom2` 至 `Custom10`、`Properties` 暂时保留在系统用户资料层。这些字段属于现有 Turalyon 的可扩展用户资料能力，不能直接等同于 libtly 业务数据。

## 4. 用户身份接口

### 4.1 UserRef

用户的业务关联使用稳定的身份引用。

```go
package identity

type UserRef struct {
    Owner string
    Name  string
}
```

当前 Turalyon User 的数据库主键是 `Owner + Name`，第一阶段沿用这一标识。

如果后续确认 `Id` 具有不可变且唯一的身份标识语义，再考虑切换。此次拆分不擅自改变用户标识规则。

### 4.2 UserInfo

业务模块只需要有限的用户信息。

```go
package identity

type UserInfo struct {
    Ref         UserRef
    ID          string
    DisplayName string
    Email       string
    Avatar      string
    IsActive    bool
}
```

`UserInfo` 是业务侧的用户上下文，不是完整的 Turalyon User。

### 4.3 UserReader

由 libtly 定义接口，由宿主侧实现。

```go
package identity

type UserReader interface {
    GetUser(ctx context.Context, ref UserRef) (*UserInfo, error)
}
```

接口约束：

- 不返回 `*model.User`。
- 不暴露密码、Token、MFA 等敏感字段。
- 不提供系统用户的新增、修改、删除接口。
- 不允许业务模块直接修改系统身份数据。
- 只提供业务场景所需要的用户信息。

### 4.4 宿主适配

`libsite` 负责将现有 User 转换成业务侧 UserInfo。

```text
libsite/
├── model/
│   └── user.go
│
└── adapter/
    └── identity/
        └── user_reader.go
```

适配实现负责：

1. 根据 UserRef 查询系统用户。
2. 判断用户是否存在。
3. 将系统 User 转换成 UserInfo。
4. 不向业务层暴露系统 User 对象。

## 5. 授权接口

身份读取与授权判断是两个不同的职责。

业务模块需要判断用户是否有权执行某项操作时，使用独立的 Authorizer。

```go
package authorization

type Authorizer interface {
    Enforce(
        ctx context.Context,
        subject string,
        object string,
        action string,
    ) (bool, error)
}
```

具体实现继续使用 Turalyon 现有的 Casbin 授权体系。

不在 libtly 中重新实现授权引擎，也不让身份读取接口承担授权职责。

## 6. Account：用户账户

### 6.1 领域职责

当前 User 中的以下字段：

```go
Balance
BalanceCredit
BalanceCurrency
```

应该迁移到独立的账户实体。

建议的数据结构：

```go
type Account struct {
    Owner    string
    Name     string
    User     identity.UserRef
    Balance  float64
    Credit   float64
    Currency string
}
```

账户是独立业务实体，不再作为 User 的内嵌字段。

### 6.2 AccountService

```go
type AccountService interface {
    GetAccount(
        ctx context.Context,
        user identity.UserRef,
    ) (*Account, error)

    Credit(
        ctx context.Context,
        req CreditRequest,
    ) error

    Debit(
        ctx context.Context,
        req DebitRequest,
    ) error
}
```

账户服务负责：

- 获取用户账户。
- 账户充值。
- 账户扣款。
- 账户余额校验。
- 授信额度管理。
- 币种转换。
- 账户交易记录。

### 6.3 迁移现有业务逻辑

当前 `UpdateUserBalance` 包含：

1. 用户账户币种读取。
2. 组织账户币种回退。
3. 币种转换。
4. 用户授信额度校验。
5. 组织授信额度回退。
6. 并发安全的余额更新。

这些逻辑应该整体迁入账户服务。

不能只迁移 Balance 字段，而把余额更新逻辑继续留在 `libsite/model`。

当前 `transaction.go` 中的 `updateBalanceForTransaction` 也需要随交易业务一起调整。

账户余额和交易流水必须保持一致。实现时需要使用事务保证一致性，并为重复请求提供幂等保护。

### 6.4 组织账户

`Organization` 仍然是系统核心实体，但组织账户属于业务能力。

因此：

- Organization 身份及组织管理继续留在 `libsite/model`。
- 组织余额、授信额度及交易记录归入 `libtly/account`。
- 账户服务通过组织身份引用关联组织，不直接修改系统 Organization。

## 7. Cart：购物车

### 7.1 当前问题

当前 User 中存在：

```go
Cart []ProductInfo
```

而 `ProductInfo` 定义在订单业务中。

这造成了系统 User 直接依赖订单和商品业务模型。

购物车不应该继续使用订单中的 ProductInfo。

### 7.2 独立购物车模型

建议定义：

```go
type Cart struct {
    Owner string
    Name  string
    User  identity.UserRef
    Items []CartItem
}

type CartItem struct {
    Product  identity.ResourceRef
    Quantity int
}
```

购物车保存商品引用和数量，不将商品价格、详情当作权威数据。

### 7.3 CartService

```go
type CartService interface {
    GetCart(
        ctx context.Context,
        user identity.UserRef,
    ) (*Cart, error)

    AddItem(
        ctx context.Context,
        user identity.UserRef,
        item CartItem,
    ) error

    RemoveItem(
        ctx context.Context,
        user identity.UserRef,
        product identity.ResourceRef,
    ) error

    Clear(
        ctx context.Context,
        user identity.UserRef,
    ) error
}
```

### 7.4 购物车与订单的关系

购物车和订单是两个不同的业务实体。

- Cart 保存用户当前准备购买的商品。
- Product 提供商品当前信息。
- PlaceOrder 根据购物车内容创建订单。
- Order 保存成交时的商品信息快照。

商品价格发生变化，不应影响已经创建的历史订单。

## 8. UserExtension：业务用户扩展

对于尚未形成独立业务领域的用户扩展数据，可以使用 UserExtension。

例如：

```go
type UserExtension struct {
    User  identity.UserRef
    Score int64
    Karma int64
    Rank  int64
}
```

但 UserExtension 不能成为所有业务数据的统一容器。

以下数据应当拥有独立领域：

- 账户和交易：Account。
- 购物车：Cart。
- 商品：Product。
- 订单：Order。
- 订阅：Subscription。

只有确实属于用户业务属性、又没有必要独立成领域的数据，才放入 UserExtension。

## 9. 推荐目录结构

以下是职责划分建议，不要求机械地一个文件创建一个目录。

```text
libtly/
├── identity/
│   ├── user.go
│   └── reader.go
│
├── authorization/
│   └── authorizer.go
│
├── account/
│   ├── account.go
│   ├── ledger.go
│   └── service.go
│
├── cart/
│   ├── cart.go
│   └── service.go
│
├── userext/
│   ├── user.go
│   └── service.go
│
├── product/
├── order/
├── payment/
└── transaction/
```

宿主侧：

```text
libsite/
├── model/
│   └── user.go
│
└── adapter/
    ├── identity/
    │   └── user_reader.go
    │
    └── authorization/
        └── authorizer.go
```

实际目录可以根据现有 libtly 包结构调整，不为目录结构本身增加不必要的抽象。

## 10. 模块依赖方向

依赖关系必须保持单向。

```text
             libsite
                │
                │ 实现适配
                ▼
        libtly/identity
                ▲
                │ 接口依赖
                │
       libtly 业务模块
       ├── account
       ├── cart
       ├── product
       ├── order
       └── transaction
```

具体原则：

1. `libtly` 不直接 import `libsite/model`。
2. `libtly` 定义业务需要的身份接口。
3. `libsite` 实现身份接口。
4. 系统 Model 不反向依赖 libtly。
5. 业务模块之间只通过必要的领域接口协作。
6. 不为每个 Model 和 CRUD 函数机械创建接口。

## 11. 迁移实施顺序

### 阶段一：建立身份接口

- 定义 UserRef。
- 定义 UserInfo。
- 定义 UserReader。
- 在 libsite 中实现 UserReader 适配。
- 将业务代码中直接使用 `*model.User` 的位置逐步改为 UserRef 和 UserInfo。

### 阶段二：迁移账户

- 创建独立 Account 模型。
- 创建账户表及初始化逻辑。
- 迁移 Balance、BalanceCredit、BalanceCurrency。
- 迁移 UpdateUserBalance 的业务逻辑。
- 迁移交易流水和余额更新逻辑。
- 处理组织账户与用户账户关系。
- 验证并发扣款、授信额度、币种转换及事务一致性。

### 阶段三：迁移购物车

- 创建 Cart 和 CartItem。
- 创建购物车表及初始化逻辑。
- 迁移现有 User.Cart 数据。
- 将购物车操作改为 CartService。
- 将购物车下单逻辑与订单快照逻辑分离。

### 阶段四：迁移其他用户扩展

- 审查 Score、Karma、Ranking 的实际用途。
- 确认它们是否有独立领域。
- 只有确实属于业务用户扩展的数据才进入 UserExtension。

### 阶段五：清理系统 User

所有读写调用切换完成后：

- 从 User 中删除已经迁移的业务字段。
- 删除旧的业务字段更新函数。
- 清理系统 Model 对商品、订单、账户等业务包的依赖。
- 检查数据库初始化和旧数据兼容。
- 完成相关测试。

## 12. 迁移注意事项

### 12.1 不直接删除旧字段

必须先迁移数据，再切换读写路径，最后删除旧字段。

迁移期间要避免双写不一致，明确数据切换点。

### 12.2 不复制完整 User

libtly 不创建第二套身份用户表。

业务数据通过 UserRef 关联系统用户。

### 12.3 不把 UserExtension 做成大杂烩

账户、购物车、订单、商品等都应该有自己的领域模型和服务。

### 12.4 不改变现有用户标识语义

第一阶段继续使用 Owner + Name 作为用户关联标识。若要改为 Id，需要单独设计数据迁移和兼容方案。

### 12.5 不破坏现有 Turalyon 身份能力

密码、MFA、OAuth、SAML、组织、角色和权限等系统能力继续由 `libsite/model` 管理。

## 13. 最终设计结论

用户模型拆分不是把 User 搬到另一个包，也不是给 User 套一个大接口。

最终形成四类明确职责：

| 能力 | 归属 | 核心接口或实体 |
|---|---|---|
| 用户身份 | libsite/model | User |
| 身份读取 | libtly/identity | UserReader |
| 用户授权 | 系统授权适配 | Authorizer |
| 用户账户 | libtly/account | AccountService |
| 用户购物车 | libtly/cart | CartService |
| 其他业务扩展 | libtly/userext | UserExtension |

**最终原则：系统身份独立、业务数据独立、跨层依赖接口化。**

这套设计是后续拆分 `libsite/model` 中其他业务模型的基础：系统核心提供身份和授权能力，`libtly` 通过明确的接口使用这些能力，业务数据和业务流程由 `libtly` 自己负责。

-------------------

# User、Authorization 与 Router 的职责拆分

## 1. 总体原则

系统拆分遵循三个边界：

- **Identity**：解决用户是谁。
- **Authorization**：解决用户能做什么。
- **Router**：解决外部请求如何进入系统。

三者相互协作，但不应该互相承担职责。

`libsite` 是宿主应用，负责 HTTP、认证接入、路由注册和系统管理能力。`libtly` 是业务库，负责业务模型和业务服务，不依赖具体 Web 框架。

## 2. Router 的归属

HTTP Router 留在 `libsite`。

主要原因：

1. Router 属于 HTTP 传输层，不属于业务领域。
2. Router 依赖具体 Web 框架，例如 Gin。
3. 路由涉及 URL、HTTP Method、中间件、请求参数和响应格式。
4. 业务库不应该因为使用 HTTP 而被绑定到某个 Web 框架。

因此：

- `libsite` 注册 HTTP 路由。
- `libsite` 实现 HTTP Handler。
- `libtly` 提供业务 Service。
- `libtly` 不直接注册 Gin 路由。
- `libtly` 不接收 `*gin.Context`。

## 3. Router、Handler、Service 的职责

### Router

负责：

- URL 和 HTTP Method 注册。
- 路由分组。
- 中间件配置。
- 路由版本管理。
- Handler 绑定。

### Handler

负责：

- 解析 HTTP 请求。
- 参数格式和基础校验。
- 获取当前请求的用户身份。
- 调用业务 Service。
- 将业务结果转换为 HTTP 响应。

Handler 不应该直接承载复杂业务逻辑。

### Service

负责：

- 业务规则。
- 业务数据读写。
- 业务状态变更。
- 业务操作中的授权检查。
- 事务和业务一致性。

Service 不应该依赖 Gin、HTTP Request 或 HTTP Response。

## 4. 推荐目录

```text
libsite/
├── router/
│   ├── router.go
│   ├── api.go
│   ├── admin.go
│   └── middleware/
│       ├── authentication.go
│       ├── authorization.go
│       └── ...
│
├── controller/
│   ├── user.go
│   ├── product.go
│   ├── order.go
│   └── ...
│
├── authorization/
│   ├── enforcer.go
│   ├── adapter.go
│   └── ...
│
└── adapter/
    ├── identity/
    └── authorization/

libtly/
├── identity/
├── authorization/
├── account/
├── cart/
├── product/
└── order/
```

这里的目录是职责建议，不要求机械地创建每一个目录。实际应根据现有源码中的组织方式决定是否需要调整。

## 5. 身份认证与授权的调用关系

HTTP 请求进入系统后，典型调用流程：

```text
HTTP Request
    |
    v
Router
    |
    v
Authentication Middleware
    |
    | 解析 Token / Session
    | 获取当前用户身份
    v
Handler
    |
    | 转换为业务请求
    v
Business Service
    |
    | 调用 Authorizer
    v
libsite Authorization Adapter
    |
    v
Casbin Enforcer
    |
    v
返回授权结果
```

认证与授权是两个不同阶段：

- Authentication 确认请求主体是谁。
- Authorization 判断该主体是否有权执行操作。

认证中间件可以将当前用户身份放入请求上下文，但不能把认证成功等同于拥有全部业务权限。

## 6. 路由级权限与资源级权限

需要区分两类检查。

### 路由级权限

例如：

- 是否允许访问管理后台。
- 是否允许调用某一类 API。
- 是否允许访问某个管理功能。

可以通过 Router Middleware 或 Handler 进行统一检查。

### 资源级权限

例如：

- 用户能否读取某个订单。
- 用户能否修改某个商品。
- 用户能否操作某个账户。

应当在业务 Service 中检查。

因为资源归属、状态和业务规则属于业务领域，不能只依赖路由中间件判断。

## 7. 与 Authorization 的关系

Router 不负责管理角色和 Permission。

职责划分：

| 能力 | 所属模块 |
|---|---|
| HTTP 路由注册 | libsite/router |
| HTTP Handler | libsite/controller |
| Token / Session 认证 | libsite |
| 用户身份模型 | libsite/model |
| Role / Permission 管理 | libsite/authorization |
| Casbin Enforcer | libsite/authorization |
| Authorizer 接口 | libtly/authorization |
| 业务资源权限检查 | libtly 业务 Service |

## 8. 依赖约束

```text
libsite/router
      |
      v
libsite/controller
      |
      v
libtly Service
      |
      v
libtly interfaces
```

具体约束：

1. `libtly` 不依赖 Gin。
2. `libtly` 不注册 HTTP 路由。
3. `libtly` 不直接解析 Token。
4. `libtly` 不直接依赖 Casbin。
5. `libsite` 负责把 HTTP 请求转换成业务调用。
6. 业务模块不应该通过 HTTP Handler 互相调用，应直接使用业务服务接口。

## 9. 迁移原则

1. 保留现有 HTTP Router 和路由注册机制。
2. 识别现有 Handler 中的业务逻辑。
3. 将属于业务领域的逻辑迁移到 `libtly` 对应 Service。
4. Handler 保留 HTTP 参数处理和响应转换。
5. 将认证和授权中间件的职责分清。
6. 逐步切换调用，不在拆分初期改变现有 API 路径和请求格式。

不应该为了拆分而重新实现一套 Router，也不应该把现有路由文件整体搬入 `libtly`。

## 10. 最终边界

| 层次 | 职责 | 归属 |
|---|---|---|
| HTTP Router | 请求入口和路由注册 | libsite |
| HTTP Handler | HTTP 与业务请求转换 | libsite |
| Authentication | 身份认证 | libsite |
| Identity | 系统用户身份 | libsite |
| Authorization | Casbin 权限管理和执行 | libsite |
| Authorizer | 授权接口 | libtly |
| Business Service | 业务规则和业务操作 | libtly |
| Business Model | 业务数据模型 | libtly |

核心原则：**libsite 负责接入和组织系统能力，libtly 负责提供可独立使用的业务能力。**

----------------

