local function f()
    local cfg={weight={x=2,y=3}}
    local sum=0
    for i=1,10 do
        sum=sum+cfg.weight.x
        sum=sum+cfg.weight.y
        sum=sum+math.floor(sum)
    end
    return sum
end
return f()
