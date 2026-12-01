local function f()
    local cfg={x=2,y=3}
    local sum=cfg.x+cfg.y
    sum=sum+cfg.x+cfg.y
    cfg:missing()
    return sum
end
return f()
