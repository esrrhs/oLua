local function f()
    local cfg={x=2,y=3}
    local a=cfg.x+cfg.y
    cfg.x=7
    local b=cfg.x+cfg.y
    return a,b
end
return f()
