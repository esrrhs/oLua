local function f()
    local cfg={x=2,y=3}
    local sum=cfg.x+cfg.y
    setmetatable(cfg, {})
    return sum+cfg.x+cfg.y
end
return f()
