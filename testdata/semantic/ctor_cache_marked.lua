local function f()
    local sum=0
    for i=1,10 do
        local rec={x=i,y=10,meta={weight=2}} -- opt by oLua
        sum=sum+rec.x+rec.y+rec.meta.weight
        sum=sum+rec.x+rec.y+rec.meta.weight
    end
    return sum
end
return f()
