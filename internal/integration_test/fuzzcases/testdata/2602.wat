(module
  (memory 1)
  (data (i32.const 0) "\37")
  (func (export "init")
    (memory.init 0 (i32.const 8) (i32.const 0) (i32.const 1)))
  (func (export "init_zero")
    (memory.init 0 (i32.const 8) (i32.const 0) (i32.const 0)))
)
