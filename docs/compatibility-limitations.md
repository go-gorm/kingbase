# 已知差异、限制与处理办法（2026-12-01）

适用：GORM v2（依赖 v1.31.2），金仓 MySQL V9R3C18、Oracle V9R2C16，
各自对应的原始 gokb。具体补丁版本、验证条件与数量以随包测试报告为准。
本项目不自动修改数据库配置、GORM 核心或 SDK。

## 1. 混合冲突返回值：适配层已修复

原问题：批量 DoNothing、前面的输入被跳过、只返回部分列时，字符串/复合/自定义主键
及 Raw RETURNING 表达式可能得到 Error=nil，却将新行字段写入被跳过的输入。
当前按实际返回的完整主键组合匹配输入，只有实际返回的输入被回填。
整数和字符串、已测复合键、返回标量的 GormValue/driver.Valuer、带别名的原始返回表达式已测。
仍执行单个批量 INSERT，主键 Valuer 每个输入只调用一次；内部识别列不进入用户 map。
缺失的普通整数身份主键通过原有序列分配，允许序列空洞。

单元素切片及 CreateInBatches 的单元素末批，按实际返回行直接回填唯一输入；
不因原字段非零而跳过，不追加只含返回值的 map，也不要求预先知道主键。
没有实际返回行时保持原输入不变。已测指针/值切片、指针元素、数组、map、自增主键、
无 Model 的单 map、单条服务器主键表达式和预构建单条 SQL。

对于一次含多个输入的部分 RETURNING，任意服务器表达式生成的未知主键、无主键模型、未提供 Model、
预构建的批量 SQL 等，不能安全建立输入关系时返回 ErrReturningMapping，不按位置猜测。
主键 Valuer 返回简单标量绑定已测，不等同支持任意 SQL 运算。
触发器或类型转换改变主键导致无法匹配时也报错；检查错误后再使用输入/返回值。
开启 TranslateError 后，映射错误仍保留 ErrReturningMapping 和原始原因；
存在对应 SQLSTATE 转换时，也可用 errors.Is 检查 GORM 错误，errors.As 检查原始 gokb.Error。

```go
if errors.Is(result.Error, kingbase.ErrReturningMapping) {
    return result.Error
}
if result.Error != nil {
    return result.Error
}
```

替代方式：提供显式主键，或用独立目的集合接收 INSERT ... RETURNING 的实际插入行，
不要求反向修改原输入。完整 RETURNING * 保留标准结果集语义，不等同保留跳过项的原索引。
原生 UUID 默认值、时间精度、触发器改键等特殊组合仍需专项验收。

## 2. 重复显式主键：先定义输入归属

重复主键对应多个输入，还要回填其他服务器字段时，适配器返回 ErrReturningMapping，
错误内容含 ambiguous duplicate primary keys，不静默选择第一个。
检查依据包含 MapColumns 的最终目的字段；RETURNING id 被映射到 echo 等其他字段时，
同样属于额外字段回填。映射仍指向同一个结构体主键字段时可用；map 映射到新增键名不能据此放行。
默认 Create 事务会因扫描错误回滚；自管事务或关闭默认事务时须自行处理/回滚已执行的写入。
Error!=nil 时，RowsAffected 不是已提交行数。

处理方式：按业务规则预先去重；或单独接收实际返回行，再自行建立业务关系。
已经持有普通显式主键且不需要其他服务器字段时，可只返回主键：

```go
result := db.Clauses(
    clause.OnConflict{DoNothing: true},
    clause.Returning{Columns: []clause.Column{{Name: "id"}}},
).Create(&input)
```

主键 Valuer/表达式存在转换时，不由这个例子推断重复输入也能安全回填。

## 3. Oracle 空串与 NULL：数据库语义

ora_input_emptystr_isnull 默认 on，空串被服务器当作 NULL。
原生客户端、纯 gokb 和适配器观察一致。官方基线在开启时有六个失败叶子用例，覆盖完整关联保存、
默认值、唯一列和三个 Serializer 用例。`TestUseDBInHooks` 还在顶层失败，当 `owner` 为 NULL 时，
`owner != 'admin'` 筛不出该行。验收统计应同时核对顶层和叶子结果。

方言包把 Oracle 目录中的未加引号的 SQL `NULL` 表达式视为无非空默认值。
`ora_input_emptystr_isnull=on` 时，模型的 `DEFAULT ''` 也按 SQL NULL 比较，避免重复 `AutoMigrate`
改列。关闭该参数时，`DEFAULT ''` 表示有效的空字符串默认值。带引号的 `'NULL'` 始终是字符串默认值。

- 保留 Oracle 语义：用指针/sql.NullString 表达 NULL，查询使用 IS NULL/IS NOT NULL，
  接受相关约束/默认值/序列化语义并验收业务模型。
- 必须区分空串和 NULL：业务确认后，在 Oracle DSN 明确设置
  `ora_input_emptystr_isnull=off`，重新回归；不要保留冲突的重复参数。

连接启动参数作用于池中新建连接；只执行一次 SET 可能仅影响借到的某条连接，
不能代替统一配置。SHOW 也只验证当前连接。不要默认修改整个实例或把 Oracle 参数加到 MySQL DSN。
Scan 后将 NULL 全变为空串，无法恢复已经发生的写入、查询和约束语义。
依据：[金仓 V9 Oracle 参数说明](https://help.kingbase.com.cn/v9/development/sql-plsql/compatibility-parameter/compatible-Oracle.html)。

## 4. ENUM 大小写成员：数据库目录规则

当前 enable_ci=on 的 V9R3 实例原生执行 ENUM('Alpha','alpha','READY') 即报
SQLSTATE 23505、_enum_typid_label_index。ErrEnumLabelConflict 已识别这种定义冲突并保留 SDK 错误。
普通枚举可用；不能通过合并成员、改写大小写或偷偷换类型来声称等价兼容。

必须保留这两个成员时，由厂商确认产品能力、参数/初始化方案或补丁。向厂商提供版本、
模式、参数 context 和最小建表 SQL：

```sql
SELECT version();
SHOW database_mode;
SELECT name, setting, context FROM pg_settings WHERE name = 'enable_ci';
```

本实例参数 context=internal，没有 off 实例对照，不能推荐会话 SET 即修复。
此前对列添加 COLLATE C 也没有消除系统目录冲突。选其他字段模型应作为业务模型变更验收。

## 5. 同连接/事务并发读结果：SDK 使用边界

纯 database/sql + gokb 在两模式复现 unexpected Parse response 'D'/bad connection，
顺序读取和独立池连接并发正常，不是 GORM/适配器 SQL 构建引起。
同一事务顺序 Query，完整消费并关闭 Rows，再执行下一条 SQL；真正并发使用池内独立连接。
需要整体原子事务时，不要简单拆成多个独立事务换取并发，应在同一事务内顺序执行。
若产品必须支持活跃结果集交错读取，需 SDK 维护方确认契约与结果流管理，提供对应 SDK
和只含 SELECT 的最小复现及对照，不能仅凭此现象认定服务器协议有 bug。

## 6. 并行迁移竞态：GORM 核心共享写

v1.31.1 的 schema.ParseIndexes 写共享 Field.UniqueIndex，纯 GORM、无数据库程序即可复现 race；
v1.31.2 的该实现没有改变，升级不能据此认定已支持并行迁移。
启动时串行迁移，不在 goroutine 中对同模型并行 AutoMigrate：

```go
if err := db.AutoMigrate(&User{}, &Order{}); err != nil {
    return err
}
```

根治需 GORM 维护方处理并发写或验证后续版本；本项目不改核心。
调用层串行化可规避该用法，但不代表核心已支持并行迁移，也不代替多应用实例的全局迁移协调。

## 7. 迁移原子性：显式包装事务

默认 AutoMigrate 没有整体事务，约束失败前完成的 DDL 可能保留。
两种模式的对照证明，新增唯一列冲突时显式事务可回滚该加列：

```go
err := db.Transaction(func(tx *gorm.DB) error {
    return tx.AutoMigrate(&User{}, &Order{})
})
if err != nil {
    return err
}
```

事务内全部操作使用 tx，不混用外部 db，不吞掉回调错误。
复杂/破坏性迁移须另有迁移方案与预演；本例不能证明所有 DDL 和外部副作用均可整体回滚。

## 8. 泛型 Row/Rows 和 Raw：正确传表名与列映射

v1.31.2 已为结构体 T 的泛型 Row/Rows 自动补 Model，按模型及 TableName 推断表名，
不必沿用 v1.31.1 的“必须显式 Table 才能推断模型”限制。
需要指定动态表或 schema 时，仍在泛型链内写 Table；外层 db.Table 不作为传表的保证。
优先使用可返回错误的 Rows：

```go
rows, err := gorm.G[User](db).Table("users").
    Select("id", "name").Order("id").Rows(ctx)
if err != nil {
    return err
}
defer rows.Close()
// 逐行 Scan，结束后检查 rows.Err()
```

泛型参数使用结构体类型，例如 gorm.G[User]。v1.31.2 的 gorm.G[*User].Row/Rows
会因内部零值为 nil 指针而产生 ErrInvalidValue；纯 GORM、无适配器/SDK 的探针已确认这一边界。
检查 Row 是否为 nil，并检查 Scan/Rows 错误。Raw 结果列须匹配目标字段，
或用明确别名/MapColumns，不需要 SDK 猜测业务字段：

```go
var result struct{ Name string }
err := db.MapColumns(map[string]string{"display_value": "name"}).
    Raw("SELECT 'value' AS display_value").Scan(&result).Error
```

Raw SQL 仍由调用方按目标数据库编写，不自动翻译任意厂商 SQL。

## 8.1 外部连接池自动 Ping 与所有权

v1.31.2 上游在自动 Ping 失败后关闭底层连接池。使用 Config.Conn 注入外部池时，
适配器在初始化阶段接管一次自动 Ping；失败保留外部池，返回可 errors.Is 识别的原错误。
成功后恢复原连接池，并将当前 GORM 配置中的 DisableAutomaticPing 标记为 true，避免核心再次 Ping。
PrepareStmt 继续使用 GORM 的标准包装；显式 DisableAutomaticPing=true 时不执行该检查。
每次 gorm.Open 使用单独的 gorm.Config，不复用已经初始化的可变配置对象。
适配器自己创建的池仍由 GORM 在 Ping 失败时关闭。

## 9. 外键引用非唯一键：调整模型

两模式原生 SQL 都要求合法唯一引用。parent 的主键为 (id,locale)，只引用 id 并不自动满足唯一性，
可能报 SQLSTATE 42830。可引用完整复合键；业务确实保证 id 唯一时才为 id 建唯一约束。

业务明确接受没有数据库外键强制校验时，可选择 DisableForeignKeyConstraintWhenMigrating=true。
它只影响后续迁移建约束，不会自动删除已有外键；ORM 关联仍需正确的键配置。
不能自动增加与业务数据冲突的唯一约束，也不能静默取消外键来冒充兼容。

## 9.1 自动补唯一约束

外键引用非主键列、且模型通过 `uniqueIndex` 声明唯一性时，适配器会将已有的普通唯一索引
通过 `ALTER TABLE ... ADD CONSTRAINT ... UNIQUE USING INDEX ...` 挂接为外键所需的唯一约束，
复用原索引和名称。已有对应同名唯一约束时不重复创建。

只有索引列与引用列的数量、顺序和名称完全匹配，且字段及列名有效、没有 WHERE 条件、
表达式或前缀长度时，才尝试该操作。普通非唯一字段不会被自动增加唯一性；没有匹配索引时，
不额外建立唯一性，外键是否合法由数据库校验。引用元数据中的 `ReferenceSchema`、引用字段
或列名无效时返回错误，避免空指针崩溃。

## 9.2 unique 标签与已有对象名称

迁移已有列的 `unique` 标签时，按目标 schema、表及实际列查询单列唯一约束，
不要求已有约束符合 GORM 默认名称。没有对应约束时，可将同列已有的普通唯一索引
通过 `UNIQUE USING INDEX` 挂接为约束，保留原名称及索引，不重复创建索引。
部分索引、表达式索引、复合索引以及不符合普通约束挂接条件的索引不按单列约束复用。

没有可复用对象时按 GORM 命名策略创建约束；默认名已被目标 schema 中其他对象占用时，
返回明确错误，不自动换名或修改已有对象。已有数据不满足唯一性时保留数据库错误。
移除 `unique` 标签仍只处理按命名策略命名的约束；自定义名称约束需显式 `DropConstraint`。
仅声明 `uniqueIndex` 不会因此自动转换为唯一约束；外键所需的挂接行为见 9.1。

## 10. 两套同路径 gokb：构建与部署选择

两 SDK 都声明 `kingbase.com/gokb`。在使用方言的主模块中配置配套 SDK，始终使用同一个
`go.mod`；切换 SDK 时更新 `replace` 并重新构建：

```sh
go mod edit -replace=kingbase.com/gokb=/path/to/sdk/kingbase.com/gokb
go mod tidy
go build ./...
# 配置当前测试库的 KINGBASE_DSN 后，自动选择实际模式。
KINGBASE_TEST_REQUIRE_DSN=yes go test ./integration
```

同一业务需要两种模式时可分别构建并做进程隔离；或取得厂商确认的统一 SDK 后做双版本验证。
不能由现有结果推断某一 SDK 已适合两个目标版本，也不需要通过改 SQL 解决同路径依赖选择。
在甲方主工程引用时，adapter 和选定 gokb 的 replace 必须放在主工程，依赖模块的 replace 不会传递。

## 11. GetIndexes 返回范围

`GetIndexes` 返回 GORM 标准 `gorm.Index`，提供表名、索引名、有序键项、唯一及主键标记。
`Option()` 返回目录中已保存的索引存储参数，例如 `WITH (fillfactor=70)`；
没有已保存的存储参数时返回空字符串，不补写数据库默认值。

标准接口没有 `Where()`、`Comment()`、`Type()`，模型定义中的 `schema.Index` 才有这些字段。
本接口不返回完整的谓词、注释、访问方法、排序等 DDL 信息，也不将它们合并到 `Option()`。
需要完整定义时，应按目标 schema 查询数据库目录及索引定义；不能只根据本接口重建索引。

## 12. 无插入列的批量默认值输入

转换后的插入列为空且同一条语句包含多条输入时，适配器在生成 SQL 阶段返回可由
`errors.Is(err, gorm.ErrInvalidData)` 识别的错误，不执行该条 INSERT。
这包括批量空 map、零值自增主键结构体，以及 Select/Omit 后没有插入列的批量输入。
不将多行输入转换成单行 `VALUES()` 或 `DEFAULT VALUES` 后报告成功。

单行默认值插入保留两种模式各自的语法；有插入列的正常批量写入继续复用 GORM。
需要逐条写入默认值时，可使用 `CreateInBatches(input, 1)`，分批调用沿用 GORM 的事务规则。

始终先检查 Error，再使用 RowsAffected 和回填值。ErrReturningMapping 表示无法安全回填，
ErrEnumLabelConflict 表示数据库拒绝枚举定义，两者都不是功能成功的提示。

## 13. 字面量与占位符：使用词法安全入口

`kingbase.Raw(db, sql, args...)`、`kingbase.Exec(db, sql, args...)` 以及
`kingbase.Expr(sql, args...)` 在方言内先识别真实绑定位置。识别范围包括普通单引号及
双写转义、E 字符串、q 字符串、美元引用、已引用名称、嵌套块注释及行注释；
识别不代表目标数据库接受所有模式的 SQL 语法。没有验证任意会话 sql_mode 下的所有反斜杠规则。

GORM v1.31.2 的普通 `db.Raw/Exec`、`gorm.Expr` 会在方言回调之前按字符处理 `?`/`@name`。
已有字面量被改写后，执行层无法从最终 SQL 推回原模板。此类调用应迁移到上述安全入口，
或将整个文本作为绑定值；不能将本次修补理解为普通 GORM 构建接口已透明修复。

执行时将真实绑定转换为 SDK 原生 `$N`，仅在传输 SQL 中将普通注释换为空白、
将有危险符号的已引用名称编码为等值的 Unicode 标识符，保持对象名和结果列名。
优化提示与可执行注释保留；其内部含 SDK 会误解析的绑定符号时返回
`ErrSQLCompatibility`。MySQL 双引号可能表示文本，仅在明确名称位置允许编码，
其他有歧义的情况同样报该错误。已带 `U&` 前缀且仍含伪绑定的自定义 Unicode 名称，
以及未闭合引用/块注释也拒绝归一化。对象名请用反引号，文本用单引号。
调用方可用 `errors.Is(err, kingbase.ErrSQLCompatibility)` 识别该边界。

这是方言的 GORM 执行适配，不会改变直接通过 `database/sql` 调用原始 gokb 的行为。

## 14. 多条无参查询的空结果组

当 `Raw(...).Rows/Row/Scan` 的 SQL 为多条无参 `SELECT`、`VALUES` 或 `SHOW`，
方言按词法分号边界依次执行，保留首组和中间空组及列元信息。
已有事务直接复用；否则创建一个事务固定物理连接，完成结果消费后提交，失败则回滚。
这会增加数据库往返；必须完整消费并关闭 Rows，释放该事务与连接。

提前 `Close` 仍会执行剩余查询并消费结果，以保留整个批次的执行和错误语义；
`Row().Scan`/`Scan` 仅扫描首组，关闭时仍处理后续部分。检查扫描、`Rows.Err` 和
`Rows.Close` 的错误。已测同连接、上下文取消、后续语句失败、调用方事务保存点恢复。

带绑定参数的多语句、WITH 开头的批次、匿名 PL 块、过程定义、事务控制或混合 DDL/DML
不由这个分支拆分，仍交给原执行路径；不能由本次测试推断支持所有此类组合。
SELECT 内的函数仍可能有副作用，不应在读取出错后自行重试。

## 15. CALL 的首空组及 OUT 与多结果组合

读取单条 `CALL` 时，方言在执行前选择 SDK 的预编译 Query 路径，
避免默认普通 Query 丢失首空组或 OUT 绑定元信息。若已打开 GORM `PrepareStmt` 则复用其路径。
两条路径均通过适配层结果流处理跳组。临时语句在结果流关闭后释放，缓存语句由 GORM 管理。

验证覆盖两模式普通与预编译、首空组、多结果＋整数及文本 OUT、不同输入重复调用、
同一调用计数一次、`Row().Scan`、最后一组自动关闭及同事务后续查询。
OUT 值在结果全部消费或关闭后读取。不要让同一事务存在多个交错消费的活跃结果流，
该 SDK 限制仍按第 5 节处理。此适配只覆盖单条 CALL 的读取，不代表任意匿名块、
多个 CALL 串联或任意自定义 ConnPool 均已验证。

## 16. NULL OUT 接收变量复用

2026-12-01 补测中，同一 `sql.NullInt64`、`sql.NullString` 先接收 42/中文，再接收 NULL，
两套原始 gokb 都会跳过长度为 -1 的 OUT 值，接收变量因此保留旧值及 `Valid=true`。
单条 `CALL` 经过适配层时，`sql.NullInt64`、`sql.NullString`、`sql.NullBool` 和 `sql.NullFloat64`
的纯 OUT 使用每次调用独立的初始空值，在 `Exec` 成功或结果流成功关闭后回填。
`INOUT`、与 `INOUT` 共用接收变量的 OUT 及其他目标类型由驱动处理。
`TestNullableProcedureOUT` 的原始 SDK 直连分支保留失败断言，便于验证后续 SDK 版本。
这些直连诊断需要显式设置 `KINGBASE_TEST_SDK_DIAGNOSTICS=yes`；常规回归仍执行全部适配层路径。

## 17. 预编译 CALL 的结果集切换

不调用 `Next()`，直接对 CALL 的首个空结果组调用 `NextResultSet()` 时，
原始 gokb 预编译结果可能直接返回 false，丢失后续组。适配层的普通和 `PrepareStmt=true`
路径在切换结果集前都会先消费当前组，缓存的语句仍可复用。
直接使用 gokb 时，先遍历当前组至 `Next()==false`，再调用 `NextResultSet()`：

```go
for {
    for rows.Next() {
        // Scan 当前组。
    }
    if err := rows.Err(); err != nil {
        return err
    }
    if !rows.NextResultSet() {
        break
    }
}
```

`TestProcedureResultBoundaries` 覆盖适配层的跳组回归。`TestSDKResultSetControl` 的 SDK 直连
分支保留失败断言，设置 `KINGBASE_TEST_SDK_DIAGNOSTICS=yes` 后执行。贡献版本的实际执行结果见
[验证报告](release-validation.md)。
