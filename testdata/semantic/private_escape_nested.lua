local function foo(t)
    return t.x
end
local function f()
    local cfg={weight={x=2,y=3}}
    local sum=foo(cfg.weight)+foo(cfg.weight)
    return sum
end
return f()
