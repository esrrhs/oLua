local function f()
    local cfg={x=2,y=3}
    local a=cfg.x+cfg.y
    local box={t=cfg}
    box.t.x=7
    local b=cfg.x+cfg.y
    return a,b
end
return f()
