local function f()
    local cfg={weight={x=2,y=3}}
    local sum=0
    for i=1,3 do
        print(cfg.weight.x)
        sum=sum+cfg.weight.x
        sum=sum+cfg.weight.y
    end
    return sum
end
return f()
