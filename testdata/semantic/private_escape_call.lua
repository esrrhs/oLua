local hits=0
local function foo(t)
    hits=hits+1
    t.x=t.x
    return t.x
end
local function f()
    local cfg={x=2,y=3}
    local sum=foo(cfg)+foo(cfg)
    return sum,hits
end
return f()
