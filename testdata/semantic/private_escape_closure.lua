local function f()
    local cfg={x=2,y=3}
    local function bump()
        cfg.x=cfg.x+1
    end
    local a=cfg.x
    bump()
    local b=cfg.x
    return a,b
end
return f()
